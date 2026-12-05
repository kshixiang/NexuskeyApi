import { ShieldCheck } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { GroupBadge } from '@/components/group-badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Skeleton } from '@/components/ui/skeleton'
import { formatTimestampToDate } from '@/lib/format'
import { useQuery } from '@tanstack/react-query'
import { getModelAuditCards } from '../api'

type ModelAuditCardsDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

function scoreColor(score: number): string {
  if (score >= 90) return 'text-emerald-600 dark:text-emerald-400'
  if (score >= 70) return 'text-amber-600 dark:text-amber-400'
  // A 0 score is a real (worst-case) audit result, not a placeholder.
  return 'text-red-600 dark:text-red-400'
}

/**
 * Grid of quality-test cards: one per audited (group, model) pair, with the
 * latest score, best score, audit count and last audit time.
 */
export function ModelAuditCardsDialog({
  open,
  onOpenChange,
}: ModelAuditCardsDialogProps) {
  const { t } = useTranslation()

  const { data, isLoading, isError } = useQuery({
    queryKey: ['chanshui-model-cards'],
    queryFn: getModelAuditCards,
    enabled: open,
    staleTime: 60_000,
  })

  const cards = data || []

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='max-h-[85vh] max-w-4xl overflow-y-auto'>
        <DialogHeader>
          <DialogTitle>{t('Model Quality Tests')}</DialogTitle>
          <DialogDescription>
            {t('All models that have been quality-tested, with their latest reports')}
          </DialogDescription>
        </DialogHeader>

        {isLoading && (
          <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-3'>
            {Array.from({ length: 6 }).map((_, i) => (
              <Skeleton key={i} className='h-36 w-full' />
            ))}
          </div>
        )}

        {isError && (
          <div className='text-muted-foreground py-8 text-center text-sm'>
            {t('Failed to load audit report')}
          </div>
        )}

        {!isLoading && !isError && cards.length === 0 && (
          <div className='text-muted-foreground rounded-lg border border-dashed py-12 text-center text-sm'>
            {t('No audited models yet')}
          </div>
        )}

        {!isLoading && !isError && cards.length > 0 && (
          <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-3'>
            {cards.map((card) => (
              <div
                key={`${card.group}/${card.model}`}
                className='bg-card flex flex-col gap-2 rounded-xl border p-4 shadow-sm'
              >
                <div className='flex items-start justify-between gap-2'>
                  <span
                    className='line-clamp-2 break-all font-mono text-sm font-semibold'
                    title={card.model}
                  >
                    {card.model}
                  </span>
                  <GroupBadge group={card.group} size='sm' />
                </div>

                <div className='flex items-baseline gap-1.5'>
                  <ShieldCheck
                    className={`size-4 self-center ${scoreColor(card.latest_score)}`}
                  />
                  <span
                    className={`text-3xl font-bold ${scoreColor(card.latest_score)}`}
                  >
                    {card.latest_score}
                  </span>
                  <span className='text-muted-foreground text-xs'>/ 100</span>
                </div>

                <div className='text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px]'>
                  <span>
                    {t('Based on {{count}} audits', { count: card.audit_count })}
                  </span>
                  <span>
                    {t('Best')}: <span className='font-mono'>{card.best_score}</span>
                  </span>
                </div>

                <div className='text-muted-foreground/70 text-[11px]'>
                  {t('Last audited')}:{' '}
                  {formatTimestampToDate(card.last_audit_at)}
                </div>
              </div>
            ))}
          </div>
        )}

        <div className='flex justify-end'>
          <Button variant='outline' onClick={() => onOpenChange(false)}>
            {t('Close')}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  )
}
