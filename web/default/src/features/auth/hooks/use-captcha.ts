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
import { useEffect, useState } from 'react'
import i18next from 'i18next'
import { toast } from 'sonner'
import type { CaptchaProvider } from '@/components/captcha'
import { useStatus } from '@/hooks/use-status'

/**
 * Hook for managing bot-protection verification (Turnstile or reCAPTCHA).
 * The token is always sent through the existing `turnstile` request parameter.
 */
export function useCaptcha() {
  const { status } = useStatus()
  const [captchaToken, setCaptchaToken] = useState('')

  // Match the backend middleware order: Turnstile is registered first.
  const captchaProvider: CaptchaProvider =
    status?.turnstile_check && status?.turnstile_site_key
      ? 'turnstile'
      : status?.recaptcha_check && status?.recaptcha_site_key
        ? 'recaptcha'
        : 'none'
  const isCaptchaEnabled = captchaProvider !== 'none'
  const captchaSiteKey =
    captchaProvider === 'turnstile'
      ? status?.turnstile_site_key || ''
      : status?.recaptcha_site_key || ''

  // A token from the other provider is not valid after switching providers.
  useEffect(() => {
    setCaptchaToken('')
  }, [captchaProvider])

  const validateCaptcha = (): boolean => {
    if (isCaptchaEnabled && !captchaToken) {
      toast.info(
        i18next.t('Please wait a moment, human check is initializing...')
      )
      return false
    }
    return true
  }

  return {
    captchaProvider,
    isCaptchaEnabled,
    captchaSiteKey,
    captchaToken,
    setCaptchaToken,
    validateCaptcha,
  }
}
