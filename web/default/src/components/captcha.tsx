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
import { Recaptcha } from './recaptcha'
import { Turnstile } from './turnstile'

export type CaptchaProvider = 'none' | 'turnstile' | 'recaptcha'

interface CaptchaProps {
  provider: CaptchaProvider
  siteKey: string
  onVerify: (token: string) => void
  onExpire?: () => void
  className?: string
}

export function Captcha({
  provider,
  siteKey,
  onVerify,
  onExpire,
  className,
}: CaptchaProps) {
  if (provider === 'recaptcha') {
    return (
      <Recaptcha
        siteKey={siteKey}
        onVerify={onVerify}
        onExpire={onExpire}
        className={className}
      />
    )
  }
  if (provider === 'turnstile') {
    return (
      <Turnstile
        siteKey={siteKey}
        onVerify={onVerify}
        onExpire={onExpire}
        className={className}
      />
    )
  }
  return null
}
