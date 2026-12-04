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
import { useState, useEffect, useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useAuthStore } from '@/stores/auth-store'
import { getUserGroups } from '@/lib/api'
import { formatDateTimeStr } from '@/lib/format'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { Button } from '@/components/ui/button'
import { ComboboxInput } from '@/components/ui/combobox-input'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { getApiKeyModels } from '../../api'
import {
  buildCCSwitchImportURL,
  buildCodeBuddyConfig,
  resolveAbsoluteHttpURL,
  withV1Endpoint,
  type CodeBuddyConfigFormat,
} from '../../lib/cc-switch'
import type { ApiKey } from '../../types'

const APP_CONFIGS = {
  claude: {
    label: 'Claude',
    importApp: 'claude',
    modelFields: [
      { key: 'model', labelKey: 'Primary Model', required: true },
      { key: 'haikuModel', labelKey: 'Haiku Model', required: false },
      { key: 'sonnetModel', labelKey: 'Sonnet Model', required: false },
      { key: 'opusModel', labelKey: 'Opus Model', required: false },
    ],
  },
  codex: {
    label: 'Codex',
    importApp: 'codex',
    defaultModel: 'gpt-5.5',
    modelPattern: /gpt|codex/i,
    modelFields: [{ key: 'model', labelKey: 'Primary Model', required: true }],
  },
  gemini: {
    label: 'Gemini',
    importApp: 'gemini',
    modelPattern: /gemini/i,
    modelFields: [{ key: 'model', labelKey: 'Primary Model', required: true }],
  },
  grok: {
    label: 'Grok',
    importApp: 'grokbuild',
    defaultModel: 'grok-4.5',
    modelPattern: /grok/i,
    modelFields: [{ key: 'model', labelKey: 'Primary Model', required: true }],
  },
  codebuddy: {
    label: 'CodeBuddy',
    importApp: null,
    modelFields: [{ key: 'model', labelKey: 'Primary Model', required: true }],
  },
  workbuddy: {
    label: 'WorkBuddy',
    importApp: 'workbuddy',
    modelFields: [{ key: 'model', labelKey: 'Primary Model', required: true }],
  },
} as const

type AppType = keyof typeof APP_CONFIGS

function getServerAddress(): string {
  try {
    const raw = localStorage.getItem('status')
    if (raw) {
      const status = JSON.parse(raw)
      if (status.server_address) {
        return resolveAbsoluteHttpURL(String(status.server_address))
      }
    }
  } catch {
    /* empty */
  }
  return resolveAbsoluteHttpURL(window.location.origin)
}

function getDefaultModels(
  app: AppType,
  models: string[]
): Record<string, string> {
  if (app === 'claude') {
    const haikuModel = models.find((model) => /haiku/i.test(model))
    const sonnetModel = models.find((model) => /sonnet/i.test(model))
    const opusModel = models.find((model) => /opus/i.test(model))
    const claudeModel = models.find((model) => /claude/i.test(model))
    return {
      model:
        sonnetModel ??
        opusModel ??
        haikuModel ??
        claudeModel ??
        models[0] ??
        '',
      haikuModel: haikuModel ?? '',
      sonnetModel: sonnetModel ?? '',
      opusModel: opusModel ?? '',
    }
  }

  const config = APP_CONFIGS[app]
  if ('defaultModel' in config && models.includes(config.defaultModel)) {
    return { model: config.defaultModel }
  }
  const matchingModel =
    'modelPattern' in config
      ? models.find((model) => config.modelPattern.test(model))
      : undefined
  return { model: matchingModel ?? models[0] ?? '' }
}

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  token: ApiKey | null
  tokenKey: string
}

export function CCSwitchDialog(props: Props) {
  const { t } = useTranslation()
  const { copyToClipboard } = useCopyToClipboard()
  const userGroup = useAuthStore((s) => s.auth.user?.group)
  const [app, setApp] = useState<AppType>('claude')
  const [openedAt, setOpenedAt] = useState('')
  const [customName, setCustomName] = useState<string>()
  const [customModels, setCustomModels] = useState<Record<string, string>>({})

  const token = props.token
  const group = token?.group?.trim() || userGroup?.trim()
  const saleGroup = group?.startsWith('upstream-sale-') ? group : undefined
  const { data: groupsData, isPending: groupsPending } = useQuery({
    queryKey: ['user-groups'],
    queryFn: getUserGroups,
    staleTime: 5 * 60 * 1000,
    enabled: props.open && Boolean(saleGroup),
  })
  const saleGroupName =
    saleGroup && groupsData?.success
      ? groupsData.data?.[saleGroup]?.desc?.trim()
      : undefined
  const groupName =
    group === 'auto' ? t('Auto') : saleGroupName || group || t('User Group')
  const defaultName = `${groupName} ${openedAt}`
  const name = customName ?? defaultName
  const waitingForDefaultName = Boolean(
    saleGroup && groupsPending && customName === undefined
  )

  // eslint-disable-next-line @tanstack/query/exhaustive-deps -- The token ID scopes the query without exposing the secret in the cache key.
  const { data: availableModels } = useQuery({
    queryKey: [
      'api-key-models',
      token?.id,
      group,
      token?.model_limits_enabled,
      token?.model_limits,
    ],
    queryFn: ({ signal }) => getApiKeyModels(props.tokenKey, signal),
    enabled: props.open && Boolean(token && props.tokenKey),
  })

  const modelOptions = useMemo(
    () =>
      (availableModels ?? []).map((model) => ({ value: model, label: model })),
    [availableModels]
  )
  const models = {
    ...getDefaultModels(app, availableModels ?? []),
    ...customModels,
  }

  useEffect(() => {
    if (props.open) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setOpenedAt(formatDateTimeStr(new Date()))
      setApp('claude')
      setCustomName(undefined)
      setCustomModels({})
    }
  }, [props.open])

  const currentConfig = APP_CONFIGS[app]

  const handleAppChange = (val: string) => {
    setApp(val as AppType)
    setCustomModels({})
  }

  const handleSubmit = async (format: CodeBuddyConfigFormat = 'cc-switch') => {
    const model =
      app === 'codebuddy' || app === 'workbuddy'
        ? models.model?.trim()
        : models.model
    if (!model) {
      toast.warning(t('Please select a primary model'))
      return
    }
    const key = props.tokenKey.startsWith('sk-')
      ? props.tokenKey
      : `sk-${props.tokenKey}`
    const serverAddress = getServerAddress().replace(/\/+$/, '')
    if (currentConfig.importApp === null) {
      await copyToClipboard(
        buildCodeBuddyConfig(serverAddress, name, model, key, format)
      )
      return
    }
    const endpoint =
      app === 'grok' ? withV1Endpoint(serverAddress) : serverAddress
    const url = buildCCSwitchImportURL({
      app: currentConfig.importApp,
      name,
      endpoint,
      homepage: serverAddress,
      apiKey: key,
      models: app === 'workbuddy' ? { model } : models,
    })
    window.open(url, '_self')
    props.onOpenChange(false)
  }

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className='sm:max-w-md'>
        <DialogHeader>
          <DialogTitle>{t('Import to CC Switch')}</DialogTitle>
        </DialogHeader>

        <div className='space-y-4'>
          <div className='space-y-2'>
            <Label>{t('Application')}</Label>
            <RadioGroup
              value={app}
              onValueChange={handleAppChange}
              className='flex flex-wrap gap-x-4 gap-y-2'
            >
              {(
                Object.entries(APP_CONFIGS) as [
                  AppType,
                  (typeof APP_CONFIGS)[AppType],
                ][]
              ).map(([key, cfg]) => (
                <div key={key} className='flex items-center gap-2'>
                  <RadioGroupItem value={key} id={`app-${key}`} />
                  <Label htmlFor={`app-${key}`} className='cursor-pointer'>
                    {cfg.label}
                  </Label>
                </div>
              ))}
            </RadioGroup>
          </div>

          <div className='space-y-2'>
            <Label htmlFor='cc-switch-name'>{t('Name')}</Label>
            <Input
              id='cc-switch-name'
              value={name}
              onChange={(event) => setCustomName(event.target.value)}
              placeholder={defaultName}
            />
          </div>

          {currentConfig.modelFields.map((field) => (
            <div key={field.key} className='space-y-2'>
              <Label htmlFor={`cc-switch-${field.key}`}>
                {t(field.labelKey)}
                {field.required && (
                  <span className='text-destructive ml-0.5'>*</span>
                )}
              </Label>
              <ComboboxInput
                id={`cc-switch-${field.key}`}
                options={modelOptions}
                showAllOptionsWhenSelected
                value={models[field.key] || ''}
                onValueChange={(v) =>
                  setCustomModels((prev) => ({ ...prev, [field.key]: v }))
                }
                placeholder={t('Select or enter model name')}
                emptyText={t('No models found')}
              />
            </div>
          ))}

          {app === 'codebuddy' && (
            <div className='text-muted-foreground space-y-2 text-sm'>
              <p>
                {t(
                  'In CC Switch 4.0.41 or later, open CodeBuddy and choose Add Provider, then Custom. Enter a provider name and the selected model ID, paste into Configuration JSON, and save.'
                )}
              </p>
              <p>
                {t(
                  'Paste the JSON into {{path}}. If the file already exists, merge the entry into {{models}} and add its ID to {{availableModels}} if that list is in use. Then select the model with {{command}}.',
                  {
                    path: '~/.codebuddy/models.json',
                    models: 'models',
                    availableModels: 'availableModels',
                    command: '/model',
                  }
                )}
              </p>
              <Button
                variant='outline'
                size='sm'
                disabled={waitingForDefaultName}
                onClick={() => handleSubmit('models-file')}
              >
                {t('Copy Configuration')}
              </Button>
            </div>
          )}
        </div>

        <DialogFooter>
          <Button variant='outline' onClick={() => props.onOpenChange(false)}>
            {t('Cancel')}
          </Button>
          <Button disabled={waitingForDefaultName} onClick={() => handleSubmit()}>
            {app === 'codebuddy'
              ? t('Copy CC Switch JSON')
              : t('Open CC Switch')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
