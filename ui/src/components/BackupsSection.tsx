import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { DatabaseBackup } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { runBackup } from '@/api'
import { formatBytes } from '@/lib/format'
import { keys, useBackups, useInvalidate } from '@/lib/queries'
import { EmptyState, errorMessage, Panel, QueryPanel, Section, Spinner, StatusBadge, Timestamp } from './kit'
import { Button } from '@/components/ui/button'

const SHOWN = 5
/** Backups run every night: past this, one was missed. */
const LATE_MS = 26 * 3600 * 1000

/** Copies of the database (accounts, policies, scans, audit) on S3. */
export default function BackupsSection() {
  const { t } = useTranslation()
  const status = useBackups()
  const invalidate = useInvalidate()
  const [now] = useState(() => Date.now())
  const run = useMutation({
    mutationFn: runBackup,
    onSuccess: () => toast.success(t('backups.done')),
    onError: err => toast.error(errorMessage(err, t('backups.failed'))),
    onSettled: () => invalidate(keys.backups),
  })

  return (
    <Section
      id="backups"
      title={t('backups.title')}
      description={t('backups.description')}
      actions={
        status.data?.enabled && (
          <Button variant="outline" size="sm" onClick={() => run.mutate()} disabled={run.isPending}>
            {run.isPending ? <Spinner /> : <DatabaseBackup />}
            {t('backups.run')}
          </Button>
        )
      }
    >
      <QueryPanel
        query={status}
        skeletonRows={2}
        isEmpty={data => !data.enabled}
        empty={<EmptyState compact icon={DatabaseBackup} title={t('backups.offTitle')} description={t('backups.offBody')} />}
      >
        {data => {
          const latest = data.backups[0]
          const late = latest && now - new Date(latest.created_at).getTime() > LATE_MS
          return (
            <Panel>
              <div className="flex flex-wrap items-center gap-2 px-4 py-3 text-sm">
                <StatusBadge tone={data.last_error ? 'danger' : late || !latest ? 'warning' : 'success'}>
                  {data.last_error ? t('backups.statusFailed') : !latest ? t('backups.statusNone') : late ? t('backups.statusLate') : t('backups.statusOk')}
                </StatusBadge>
                <code className="min-w-0 truncate text-xs text-muted-foreground" title={data.location}>
                  {data.location}
                </code>
              </div>
              {data.last_error && <p className="border-t px-4 py-2.5 text-xs text-destructive break-words">{data.last_error}</p>}
              {data.backups.length > 0 && (
                <ul className="divide-y border-t">
                  {data.backups.slice(0, SHOWN).map(backup => (
                    <li key={backup.name} className="flex items-center gap-3 px-4 py-2 text-xs">
                      <code className="min-w-0 flex-1 truncate">{backup.name}</code>
                      <span className="tabular-nums text-muted-foreground">{formatBytes(backup.size_bytes)}</span>
                      <Timestamp value={backup.created_at} className="text-muted-foreground" />
                    </li>
                  ))}
                </ul>
              )}
              <p className="border-t px-4 py-2.5 text-xs text-muted-foreground">
                {t('backups.kept', { count: data.backups.length, keep: data.keep })}
              </p>
            </Panel>
          )
        }}
      </QueryPanel>
    </Section>
  )
}
