import { useEffect, useState } from 'react'
import { ChevronLeft, ChevronRight, RefreshCw, ScrollText, Search } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { auditTarget, describeAction, resultLabel, resultTone } from '@/lib/audit'
import { formatDateTime } from '@/lib/format'
import { useAudit } from '@/lib/queries'
import { navigate, setQueryParam, useLocation } from '@/lib/router'
import { cn } from '@/lib/utils'
import { EmptyState, ErrorState, Page, PageHeader, Panel, Segmented, StatusBadge, TableSkeleton } from '@/components/kit'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

const PAGE_SIZE = 50

function useDebounced(value: string, delay = 300): string {
  const [debounced, setDebounced] = useState(value)
  useEffect(() => {
    const id = setTimeout(() => setDebounced(value), delay)
    return () => clearTimeout(id)
  }, [value, delay])
  return debounced
}

export default function ActivityPage() {
  const { t } = useTranslation()
  const { query } = useLocation()

  // Filters live in the URL, like on the Images page. What is typed shows at
  // once; the server is asked when typing pauses.
  const search = query.get('q') ?? ''
  const failed = query.get('result') === 'failed'
  const q = useDebounced(search.trim())

  // Paging restarts whenever the filters change.
  const filterKey = `${q}|${failed}`
  const [paging, setPaging] = useState({ filterKey, offset: 0 })
  const offset = paging.filterKey === filterKey ? paging.offset : 0
  const setOffset = (next: number) => setPaging({ filterKey, offset: next })

  const audit = useAudit({ limit: PAGE_SIZE, offset, q: q || undefined, failed: failed || undefined })
  const entries = audit.data?.entries ?? []
  const total = audit.data?.total ?? 0
  const filtered = q !== '' || failed

  return (
    <Page>
      <PageHeader
        title={t('activity.title')}
        description={t('activity.description')}
        actions={
          <Button variant="outline" size="sm" onClick={() => audit.refetch()} disabled={audit.isFetching}>
            <RefreshCw className={cn(audit.isFetching && 'animate-spin')} />
            {t('kit.refresh')}
          </Button>
        }
      />

      <div className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-56 flex-1">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
            <Input
              type="search"
              value={search}
              onChange={event => setQueryParam('q', event.target.value, { replace: true })}
              placeholder={t('activity.search')}
              aria-label={t('activity.search')}
              className="bg-card pl-8"
            />
          </div>
          <Segmented
            label={t('activity.show')}
            value={failed ? 'failed' : 'all'}
            onChange={value => setQueryParam('result', value === 'failed' ? 'failed' : null, { replace: true })}
            options={(['all', 'failed'] as const).map(value => ({ value, label: t(`activity.${value}`) }))}
          />
        </div>

        <Panel>
          {audit.isPending ? (
            <TableSkeleton rows={8} />
          ) : audit.isError ? (
            <ErrorState error={audit.error} onRetry={() => audit.refetch()} />
          ) : entries.length === 0 ? (
            <EmptyState
              icon={ScrollText}
              title={filtered ? t('activity.noMatch') : t('activity.emptyTitle')}
              description={filtered ? undefined : t('activity.emptyBody')}
            >
              {filtered && (
                <Button variant="outline" size="sm" onClick={() => navigate('/activity', { replace: true })}>
                  {t('activity.clearFilters')}
                </Button>
              )}
            </EmptyState>
          ) : (
            <Table className={audit.isPlaceholderData ? 'opacity-60 transition-opacity' : undefined}>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead className="hidden px-4 md:table-cell">{t('activity.when')}</TableHead>
                  <TableHead className="hidden md:table-cell">{t('activity.actor')}</TableHead>
                  <TableHead className="px-4 md:px-2">{t('activity.action')}</TableHead>
                  <TableHead className="hidden md:table-cell">{t('activity.target')}</TableHead>
                  <TableHead className="hidden lg:table-cell">{t('activity.sourceIp')}</TableHead>
                  <TableHead className="px-4 text-right">{t('activity.result')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {entries.map(entry => {
                  const action = describeAction(entry.action, t)
                  const target = auditTarget(entry)
                  const at = entry.at.endsWith('Z') ? entry.at : entry.at + 'Z'
                  return (
                    <TableRow key={entry.id}>
                      <TableCell className="hidden px-4 text-xs text-muted-foreground md:table-cell">
                        <time dateTime={at}>{formatDateTime(at)}</time>
                      </TableCell>
                      <TableCell className="hidden max-w-40 truncate font-medium md:table-cell">
                        {entry.actor || <span className="font-normal text-muted-foreground">{t('audit.anonymous')}</span>}
                      </TableCell>
                      <TableCell
                        className="max-w-0 px-4 md:max-w-56 md:truncate md:px-2"
                        title={action.raw ?? entry.details}
                      >
                        <span className="block truncate">{action.label}</span>
                        {/* On a phone, the other columns fold under the action. */}
                        <span className="block space-y-0.5 text-xs text-muted-foreground md:hidden">
                          {target && <code className="block truncate text-foreground">{target}</code>}
                          <span className="block truncate">
                            {entry.actor || t('audit.anonymous')}, {formatDateTime(at)}
                          </span>
                        </span>
                      </TableCell>
                      <TableCell className="hidden max-w-64 truncate font-mono text-xs md:table-cell" title={entry.details}>
                        {target || <span className="font-sans text-muted-foreground">—</span>}
                      </TableCell>
                      <TableCell className="hidden font-mono text-xs text-muted-foreground lg:table-cell">
                        {entry.source_ip || '—'}
                      </TableCell>
                      <TableCell className="w-px px-4 text-right">
                        <StatusBadge tone={resultTone(entry.result)}>{resultLabel(entry.result, t)}</StatusBadge>
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          )}
        </Panel>

        {total > 0 && (
          <div className="flex items-center justify-between text-xs text-muted-foreground">
            <span className="tabular-nums">
              {t('kit.range', { from: offset + 1, to: Math.min(offset + PAGE_SIZE, total), total })}
            </span>
            {total > PAGE_SIZE && (
              <div className="flex gap-1">
                <Button
                  variant="outline"
                  size="icon-sm"
                  disabled={offset === 0}
                  onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}
                  aria-label={t('kit.previousPage')}
                >
                  <ChevronLeft />
                </Button>
                <Button
                  variant="outline"
                  size="icon-sm"
                  disabled={offset + PAGE_SIZE >= total}
                  onClick={() => setOffset(offset + PAGE_SIZE)}
                  aria-label={t('kit.nextPage')}
                >
                  <ChevronRight />
                </Button>
              </div>
            )}
          </div>
        )}
      </div>
    </Page>
  )
}
