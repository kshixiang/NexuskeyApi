/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useEffect, useRef } from 'react'

declare global {
  interface Window {
    grecaptcha?: {
      render: (element: HTMLElement, options: Record<string, unknown>) => number
      reset: (widgetId: number) => void
    }
    __onRecaptchaLoad?: () => void
  }
}

let loadPromise: Promise<void> | null = null

function loadRecaptcha(): Promise<void> {
  if (window.grecaptcha?.render) return Promise.resolve()
  if (loadPromise) return loadPromise
  loadPromise = new Promise((resolve) => {
    window.__onRecaptchaLoad = () => resolve()
    const scriptId = 'google-recaptcha'
    if (document.getElementById(scriptId)) return
    const s = document.createElement('script')
    s.id = scriptId
    s.src =
      'https://www.google.com/recaptcha/api.js?onload=__onRecaptchaLoad&render=explicit'
    s.async = true
    s.defer = true
    document.head.appendChild(s)
  })
  return loadPromise
}

interface RecaptchaProps {
  siteKey: string
  onVerify: (token: string) => void
  onExpire?: () => void
  className?: string
}

export function Recaptcha({
  siteKey,
  onVerify,
  onExpire,
  className,
}: RecaptchaProps) {
  const ref = useRef<HTMLDivElement | null>(null)
  const widgetId = useRef<number | null>(null)

  useEffect(() => {
    let cancelled = false
    loadRecaptcha().then(() => {
      if (cancelled || !ref.current || !window.grecaptcha) return
      try {
        widgetId.current = window.grecaptcha.render(ref.current, {
          sitekey: siteKey,
          callback: (token: string) => onVerify(token),
          'expired-callback': () => onExpire?.(),
          'error-callback': () => onExpire?.(),
        })
      } catch {
        /* empty */
      }
    })
    return () => {
      cancelled = true
      if (widgetId.current !== null) {
        try {
          window.grecaptcha?.reset(widgetId.current)
        } catch {
          /* empty */
        }
        widgetId.current = null
      }
    }
  }, [siteKey, onVerify, onExpire])

  return <div ref={ref} className={className} />
}
