import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ShieldCheck } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { GroupBadge } from '@/components/group-badge'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatTimestampToDate } from '@/lib/format'
import { getModelAuditScores } from '../api'

type ModelDetailsAuditProps = {
  model: string
  groups: string[]
}

function scoreColor(score: number): string {
  if (score >= 90) return 'text-emerald-600 dark:text-emerald-400'
  if (score >= 70) return 'text-amber-600 dark:text-amber-400'
  // A 0 score is a real (worst-case) audit result, not a placeholder.
  return 'text-red-600 dark:text-red-400'
}

export function ModelDetailsAudit({ model, groups }: ModelDetailsAuditProps) {
  const { t } = useTranslation()
  const [group, setGroup] = useState(groups[0] || '')

  const { data, isLoading, isError } = useQuery({
    queryKey: ['chanshui-model-scores', group, model],
    queryFn: () => getModelAuditScores(group, model),
    enabled: Boolean(group && model),
    staleTime: 60_000,
  })

  if (groups.length === 0) {
    return (
      <div className='text-muted-foreground py-8 text-center text-sm'>
        {t('No available groups for this model')}
      </div>
    )
  }

  return (
    <div className='space-y-4'>
      <div className='flex items-center gap-3'>
        <span className='text-muted-foreground text-xs'>
          {t('Group')}
        </span>
        <Select value={group} onValueChange={setGroup}>
          <SelectTrigger className='w-40'>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {groups.map((g) => (
              <SelectItem key={g} value={g}>
                {g}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <GroupBadge group={group} size='sm' />
      </div>

      {isLoading && <Skeleton className='h-40 w-full' />}

      {isError && (
        <div className='text-muted-foreground py-8 text-center text-sm'>
          {t('Failed to load audit report')}
        </div>
      )}

      {data && (
        (() => {
          const hasAudits = data.history.length > 0
          return (
            <div className='grid gap-4 sm:grid-cols-[180px_1fr]'>
              <div className='bg-card flex flex-col items-center justify-center rounded-xl border p-4'>
                <ShieldCheck className='text-muted-foreground mb-2 size-5' />
                <span className='text-muted-foreground text-xs'>
                  {t('Current Score')}
                </span>
                <span
                  className={`text-4xl font-bold ${
                    hasAudits
                      ? scoreColor(data.current_score)
                      : 'text-muted-foreground'
                  }`}
                >
                  {hasAudits ? data.current_score : '-'}
                </span>
                <span className='text-muted-foreground text-xs'>/ 100</span>
                <span className='text-muted-foreground mt-2 text-[11px]'>
                  {t('Based on {{count}} audits', { count: data.history.length })}
                </span>
              </div>

              <div className='space-y-3'>
                <div>
                  <h4 className='mb-2 text-sm font-medium'>{t('History')}</h4>
                  {data.history.length === 0 ? (
                    <div className='text-muted-foreground rounded-lg border border-dashed py-8 text-center text-sm'>
                      {t('No audit report for this model in this group')}
                    </div>
                  ) : (
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>{t('Audit Time')}</TableHead>
                          <TableHead className='text-right'>{t('Score')}</TableHead>
                          <TableHead className='text-right'>
                            {t('Sample Count')}
                          </TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {data.history.map((item) => (
                          <TableRow key={item.created_at}>
                            <TableCell className='text-xs'>
                              {formatTimestampToDate(item.created_at)}
                            </TableCell>
                            <TableCell
                              className={`text-right font-mono font-semibold ${scoreColor(item.score)}`}
                            >
                              {item.score}
                            </TableCell>
                            <TableCell className='text-muted-foreground text-right text-xs'>
                              {item.sample_count}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  )}
                </div>
                <p className='text-muted-foreground text-[11px]'>
                  {t('Lowest score across channels at the same time')}
                </p>
              </div>
            </div>
          )
        })()
      )}
    </div>
  )
}
