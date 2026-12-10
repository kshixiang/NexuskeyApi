package helper

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"

	"github.com/gin-gonic/gin"
)

const (
	InitialScannerBufferSize    = 64 << 10 // 64KB (64*1024)
	DefaultMaxScannerBufferSize = 64 << 20 // 64MB (64*1024*1024) default SSE buffer size
	DefaultPingInterval         = 10 * time.Second
)

func getScannerBufferSize() int {
	if constant.StreamScannerMaxBufferMB > 0 {
		return constant.StreamScannerMaxBufferMB << 20
	}
	return DefaultMaxScannerBufferSize
}

func StreamScannerHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo, dataHandler func(data string, sr *StreamResult)) (upstreamErr *types.NewAPIError) {

	if resp == nil || dataHandler == nil {
		return
	}

	// Keep diagnostics on a prepared stream and start fresh on a relay retry.
	if info.StreamStatus == nil || info.StreamStatus.EndReason != relaycommon.StreamEndReasonNone {
		info.StreamStatus = relaycommon.NewStreamStatus()
	}
	status := info.StreamStatus

	streamingTimeout := time.Duration(constant.StreamingTimeout) * time.Second

	var (
		errorChan   = make(chan *types.NewAPIError, 1)
		scanner     = bufio.NewScanner(resp.Body)
		ticker      = time.NewTicker(streamingTimeout)
		pingTicker  *time.Ticker
		writeMutex  sync.Mutex
		wg          sync.WaitGroup
		scanReason  relaycommon.StreamEndReason
		scanErr     error
		scannerDone = make(chan struct{})
		handlerDone = make(chan struct{})
	)

	generalSettings := operation_setting.GetGeneralSetting()
	pingEnabled := generalSettings.PingIntervalEnabled && !info.DisablePing
	pingInterval := time.Duration(generalSettings.PingIntervalSeconds) * time.Second
	if pingInterval <= 0 {
		pingInterval = DefaultPingInterval
	}

	if pingEnabled {
		pingTicker = time.NewTicker(pingInterval)
	}

	if common.DebugEnabled {
		// print timeout and ping interval for debugging
		println("relay timeout seconds:", common.RelayTimeout)
		println("relay max idle conns:", common.RelayMaxIdleConns)
		println("relay max idle conns per host:", common.RelayMaxIdleConnsPerHost)
		println("streaming timeout seconds:", int64(streamingTimeout.Seconds()))
		println("ping interval seconds:", int64(pingInterval.Seconds()))
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
		ticker.Stop()
		if pingTicker != nil {
			pingTicker.Stop()
		}

		// 等待所有 goroutine 退出，最多等待5秒
		done := make(chan struct{})
		gopool.Go(func() {
			wg.Wait()
			close(done)
		})

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			logger.LogError(c, "timeout waiting for goroutines to exit")
		}
		select {
		case upstreamErr = <-errorChan:
		default:
		}

		if status.IsNormalEnd() && !status.HasErrors() {
			logger.LogInfo(c, fmt.Sprintf("stream ended: %s", status.Summary()))
		} else {
			logger.LogError(c, fmt.Sprintf("stream ended: %s, received=%d", status.Summary(), info.ReceivedResponseCount))
		}
	}()

	scanner.Buffer(make([]byte, InitialScannerBufferSize), getScannerBufferSize())
	scanner.Split(bufio.ScanLines)
	SetEventStreamHeaders(c)

	// Handle ping data sending with improved error handling
	if pingEnabled && pingTicker != nil {
		wg.Add(1)
		gopool.Go(func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					logger.LogError(c, fmt.Sprintf("ping goroutine panic: %v", r))
					status.SetEndReason(relaycommon.StreamEndReasonPanic, fmt.Errorf("ping panic: %v", r))
					cancel()
				}
				if common.DebugEnabled {
					println("ping goroutine exited")
				}
			}()

			// 添加超时保护，防止 goroutine 无限运行
			maxPingDuration := 30 * time.Minute // 最大 ping 持续时间
			pingTimeout := time.NewTimer(maxPingDuration)
			defer pingTimeout.Stop()

			for {
				select {
				case <-pingTicker.C:
					// 使用超时机制防止写操作阻塞
					done := make(chan error, 1)
					gopool.Go(func() {
						writeMutex.Lock()
						defer writeMutex.Unlock()
						if ctx.Err() == nil {
							done <- PingData(c)
						}
					})

					select {
					case err := <-done:
						if err != nil {
							logger.LogError(c, "ping data error: "+err.Error())
							status.SetEndReason(relaycommon.StreamEndReasonPingFail, err)
							return
						}
						if common.DebugEnabled {
							println("ping data sent")
						}
					case <-time.After(10 * time.Second):
						logger.LogError(c, "ping data send timeout")
						status.SetEndReason(relaycommon.StreamEndReasonPingFail, fmt.Errorf("ping send timeout"))
						return
					case <-ctx.Done():
						return
					}
				case <-ctx.Done():
					return
				case <-c.Request.Context().Done():
					// 监听客户端断开连接
					return
				case <-pingTimeout.C:
					logger.LogError(c, "ping goroutine max duration reached")
					return
				}
			}
		})
	}

	dataChan := make(chan string, 10)

	wg.Add(1)
	gopool.Go(func() {
		defer wg.Done()
		defer close(handlerDone)
		defer func() {
			if r := recover(); r != nil {
				logger.LogError(c, fmt.Sprintf("data handler goroutine panic: %v", r))
				status.SetEndReason(relaycommon.StreamEndReasonPanic, fmt.Errorf("handler panic: %v", r))
			}
		}()
		sr := newStreamResult(status)
		for data := range dataChan {
			if ctx.Err() != nil {
				return
			}
			func() {
				writeMutex.Lock()
				defer writeMutex.Unlock()
				if ctx.Err() == nil {
					sr.reset()
					dataHandler(data, sr)
				}
			}()
			if sr.IsStopped() {
				return
			}
		}
		// The scanner publishes its result before closing dataChan. Apply it after
		// the callbacks have drained the queue and had a chance to stop the stream.
		if scanReason != relaycommon.StreamEndReasonNone {
			status.SetEndReason(scanReason, scanErr)
		}
	})

	// Scanner goroutine with improved error handling
	wg.Add(1)
	common.RelayCtxGo(ctx, func() {
		defer wg.Done()
		defer close(scannerDone)
		defer close(dataChan)
		defer func() {
			if r := recover(); r != nil {
				logger.LogError(c, fmt.Sprintf("scanner goroutine panic: %v", r))
				scanReason = relaycommon.StreamEndReasonPanic
				scanErr = fmt.Errorf("scanner panic: %v", r)
			}
			if common.DebugEnabled {
				println("scanner goroutine exited")
			}
		}()

		var event string
		for scanner.Scan() {
			// 检查是否需要停止
			select {
			case <-ctx.Done():
				return
			default:
			}

			ticker.Reset(streamingTimeout)
			data := scanner.Text()
			if common.DebugEnabled {
				println(data)
			}

			if data == "" {
				event = ""
			}
			if strings.HasPrefix(data, "event:") {
				event = strings.TrimSpace(strings.TrimPrefix(data, "event:"))
				continue
			}
			if len(data) < 6 {
				continue
			}
			if data[:5] != "data:" && data[:6] != "[DONE]" {
				continue
			}
			data = data[5:]
			data = strings.TrimSpace(data)
			if data == "" {
				continue
			}
			if !strings.HasPrefix(data, "[DONE]") {
				if event == "error" || strings.Contains(data, "error") || strings.Contains(data, `"Error"`) || strings.Contains(data, "fail") || strings.Contains(data, `\u`) {
					if err := service.UpstreamPayloadError([]byte(data), event); err != nil {
						scanReason = relaycommon.StreamEndReasonHandlerStop
						scanErr = err
						errorChan <- err
						return
					}
				}
				info.SetFirstResponseTime()
				info.ReceivedResponseCount++

				select {
				case dataChan <- data:
				case <-ctx.Done():
					return
				}
			} else {
				scanReason = relaycommon.StreamEndReasonDone
				if common.DebugEnabled {
					println("received [DONE], stopping scanner")
				}
				return
			}
		}

		if ctx.Err() != nil {
			return
		}
		if err := scanner.Err(); err != nil && err != io.EOF {
			logger.LogError(c, "scanner error: "+err.Error())
			scanReason = relaycommon.StreamEndReasonScannerErr
			scanErr = err
			return
		}
		scanReason = relaycommon.StreamEndReasonEOF
	})

	requestCtx := c.Request.Context()
	select {
	case <-ticker.C:
		status.SetEndReason(relaycommon.StreamEndReasonTimeout, nil)
	case <-handlerDone:
	case <-ctx.Done():
	case <-requestCtx.Done():
		status.SetEndReason(relaycommon.StreamEndReasonClientGone, requestCtx.Err())
	case <-scannerDone:
		// Upstream has finished, so its idle timeout no longer applies while
		// queued events are being written to the client.
		select {
		case <-handlerDone:
		case <-ctx.Done():
		case <-requestCtx.Done():
			status.SetEndReason(relaycommon.StreamEndReasonClientGone, requestCtx.Err())
		}
	}
	return
}
