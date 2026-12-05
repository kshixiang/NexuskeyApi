import { useCallback, useEffect, useRef, useState } from 'react'
import axios from 'axios'
import { Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { formatTimestampToDate } from '@/lib/format'
import {
  getChanshuiAudit,
  listChanshuiAudits,
  startChanshuiAudit,
} from '../../api'
import type { ChanshuiAuditRecord } from '../../types'
import { useChannels } from '../channels-provider'

type ChanshuiAuditDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  // When used outside the channels table (e.g. the upstream quotes panel),
  // pass the channel explicitly instead of relying on ChannelsProvider.
  channelId?: number
  modelsOverride?: string[]
}

const SECTIONS = [
  'fingerprint',
  'injection',
  'cache',
  'tools',
  'web',
  'knowledge',
  'token_inflation',
  'thinking',
  'deepseek_official',
  'kimi_kvv',
  'iq',
  'vision',
]

const TERMINAL_STATUSES = ['done', 'partial', 'cancelled', 'expired', 'failed']

function parseVerdict(verdict: string): Record<string, unknown> {
  if (!verdict) return {}
  try {
    const parsed = JSON.parse(verdict)
    return parsed && typeof parsed === 'object' ? parsed : {}
  } catch {
    return {}
  }
}

function parseProbes(probes: string): Array<Record<string, unknown>> {
  if (!probes) return []
  try {
    const parsed = JSON.parse(probes)
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}

export function ChanshuiAuditDialog({
  open,
  onOpenChange,
  channelId,
  modelsOverride,
}: ChanshuiAuditDialogProps) {
  const { t } = useTranslation()
  const { currentRow } = useChannels()
  const effectiveChannelId = channelId ?? currentRow?.id ?? 0
  const models = modelsOverride ?? (currentRow?.models || '')
    .split(',')
    .map((m) => m.trim())
    .filter(Boolean)

  const [model, setModel] = useState('')
  const [selectedSections, setSelectedSections] = useState<string[]>(SECTIONS)
  const [record, setRecord] = useState<ChanshuiAuditRecord | null>(null)
  const [history, setHistory] = useState<ChanshuiAuditRecord[]>([])
  const [pollReady, setPollReady] = useState(false)
  const [cooldown, setCooldown] = useState(0)
  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null)

  const clearTimer = useCallback(() => {
    if (timerRef.current) {
      clearInterval(timerRef.current)
      timerRef.current = null
    }
  }, [])

  useEffect(() => {
    if (!open || !effectiveChannelId) return
    setModel(models[0] || '')
    setRecord(null)
    setHistory([])
    setPollReady(false)
    setSelectedSections(SECTIONS)
    listChanshuiAudits(effectiveChannelId, 10)
      .then((res) => {
        const rows = res.data || []
        setHistory(rows)
        // Resume live polling for an unfinished audit left over from a
        // previous session (e.g. the dialog was closed while it was running).
        const pending = rows.find((r) => !TERMINAL_STATUSES.includes(r.status))
        if (pending) {
          setRecord(pending)
          setPollReady(true)
        }
      })
      .catch(() => setHistory([]))
  }, [open, effectiveChannelId])

  useEffect(() => {
    if (cooldown <= 0) return
    const t = setTimeout(() => setCooldown((v) => v - 1), 1000)
    return () => clearTimeout(t)
  }, [cooldown])

  useEffect(() => {
    if (!pollReady || !record) return
    if (TERMINAL_STATUSES.includes(record.status)) {
      clearTimer()
      return
    }
    clearTimer()
    timerRef.current = setInterval(async () => {
      try {
        const res = await getChanshuiAudit(record.id)
        if (!res.success || !res.data) return
        setRecord(res.data)
        if (TERMINAL_STATUSES.includes(res.data.status)) {
          clearTimer()
          const refreshed = await listChanshuiAudits(effectiveChannelId, 10)
          setHistory(refreshed.data || [])
        }
      } catch {
        // transient poll error: keep the current record and retry next tick
      }
    }, 5000)
    return clearTimer
  }, [pollReady, record?.id, record?.status, clearTimer])

  useEffect(() => {
    if (!open) clearTimer()
    return clearTimer
  }, [open, clearTimer])

  const handleStart = async () => {
    if (!effectiveChannelId || !model) return
    setPollReady(false)
    try {
      const res = await startChanshuiAudit({
        channel_id: effectiveChannelId,
        model,
        sections: selectedSections,
      })
      if (!res.success || !res.data) {
        toast.error(res.message || t('Failed to start audit'))
        return
      }
      setRecord(res.data)
      setPollReady(true)
    } catch (err) {
      if (axios.isAxiosError(err) && err.response?.status === 429) {
        const retryAfter =
          (err.response.data as { retry_after?: number })?.retry_after || 60
        setCooldown(retryAfter)
        toast.error(t('Rate limited, retry in {{seconds}}s', { seconds: retryAfter }))
      } else {
        toast.error(t('Failed to start audit'))
      }
    }
  }

  const toggleSection = (section: string, checked: boolean) => {
    setSelectedSections((prev) =>
      checked ? [...prev, section] : prev.filter((s) => s !== section)
    )
  }

  const verdict = record ? parseVerdict(record.verdict) : {}
  const probes = record ? parseProbes(record.probes) : []
  const isRunning = record && !TERMINAL_STATUSES.includes(record.status)

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='max-h-[85vh] max-w-2xl overflow-y-auto'>
        <DialogHeader>
          <DialogTitle>{t('Model Quality Audit')}</DialogTitle>
          <DialogDescription>
            {t('Run a quality audit on this channel and model via chanshui.dev')}
          </DialogDescription>
        </DialogHeader>

        {effectiveChannelId > 0 && (
          <div className='space-y-4'>
            <div className='space-y-2'>
              <Label>{t('Model')}</Label>
              <Select value={model} onValueChange={setModel}>
                <SelectTrigger>
                  <SelectValue placeholder={t('Select a model')} />
                </SelectTrigger>
                <SelectContent>
                  {models.map((m) => (
                    <SelectItem key={m} value={m}>
                      {m}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <div className='space-y-2'>
              <Label>{t('Sections')}</Label>
              <div className='grid grid-cols-2 gap-2'>
                {SECTIONS.map((section) => (
                  <label key={section} className='flex items-center gap-2 text-sm'>
                    <Checkbox
                      checked={selectedSections.includes(section)}
                      onCheckedChange={(checked) =>
                        toggleSection(section, checked === true)
                      }
                    />
                    {section}
                  </label>
                ))}
              </div>
            </div>

            <div className='text-muted-foreground text-xs'>
              {t('Rate limit: 1 audit per IP every 60 seconds')}
            </div>

            <Button
              onClick={handleStart}
              disabled={!model || isRunning || cooldown > 0}
            >
              {isRunning && <Loader2 className='mr-2 size-4 animate-spin' />}
              {cooldown > 0
                ? t('Retry in {{seconds}}s', { seconds: cooldown })
                : t('Start Audit')}
            </Button>

            {record && (
              <div className='space-y-3 rounded-lg border p-3'>
                <div className='flex items-center justify-between'>
                  <span className='font-medium'>{record.model}</span>
                  <span className='text-muted-foreground text-xs'>
                    {record.status}
                  </span>
                </div>
                {isRunning ? (
                  <div className='text-muted-foreground flex items-center gap-2 text-sm'>
                    <Loader2 className='size-4 animate-spin' />
                    {t('Polling, refreshes every 5 seconds')}
                  </div>
                ) : (
                  <>
                    <div className='text-2xl font-bold'>
                      {t('Score')}: {record.total_score || '-'}
                    </div>
                    <div className='space-y-1 text-sm'>
                      {Object.entries(verdict).map(([key, value]) => (
                        <div
                          key={key}
                          className='flex justify-between border-b py-1'
                        >
                          <span>{key}</span>
                          <span className='font-mono'>
                            {typeof value === 'object'
                              ? JSON.stringify(value)
                              : String(value)}
                          </span>
                        </div>
                      ))}
                    </div>
                    {probes.length > 0 && (
                      <div className='space-y-1 text-xs'>
                        {probes.map((probe, index) => (
                          <div key={index} className='flex justify-between'>
                            <span>{String(probe.name || probe.id || index)}</span>
                            <span>{String(probe.status || '')}</span>
                          </div>
                        ))}
                      </div>
                    )}
                  </>
                )}
              </div>
            )}

            {history.length > 0 && (
              <div className='space-y-2'>
                <Label>{t('History')}</Label>
                <div className='space-y-1 text-sm'>
                  {history.map((item) => (
                    <div
                      key={item.id}
                      className='flex justify-between border-b py-1'
                    >
                      <span>{formatTimestampToDate(item.created_at)}</span>
                      <span className='font-mono'>
                        {item.total_score || '-'} · {item.status}
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        )}
        <DialogFooter>
          <Button variant='outline' onClick={() => onOpenChange(false)}>
            {t('Close')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
