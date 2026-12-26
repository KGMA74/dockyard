import { useState } from 'react'
import { ChevronRight, Library as LibraryIcon, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { deletePackageVersion, type LibraryVersion } from '@/api'
import { formatBytes } from '@/lib/format'
import { installSnippet, installTools, isPrerelease, libraryName, type InstallTool, type LibraryFormat } from '@/lib/libraries'
import { keys, useInvalidate, usePackageVersions, useScans } from '@/lib/queries'
import { Link, navigate } from '@/lib/router'
import { useSession } from '@/lib/session'
import { cn } from '@/lib/utils'
import DeleteModal from '@/components/DeleteModal'
import { TagScanCell } from '@/components/RepoShortcuts'
import {
  BreakableName,
  CodeBlock,
  CopyButton,
  EmptyState,
  isUnavailable,
  Page,
  PageHeader,
  Panel,
  QueryPanel,
  RowAction,
  Section,
  Segmented,
  StatusBadge,
  Timestamp,
} from '@/components/kit'
import { Button } from '@/components/ui/button'

function InstallPanel({ format, name, version }: { format: LibraryFormat; name: string; version: string }) {
  const { t } = useTranslation()
  const tools = installTools(format)
  const [tool, setTool] = useState<InstallTool>(tools[0])
  return (
    <Section
      title={t('library.install')}
      description={
        <>
          {t('library.installBody')}{' '}
          <Link to="/libraries#guide" className="font-medium text-primary underline-offset-4 hover:underline">
            {t('library.setUp')}
          </Link>
        </>
      }
      actions={
        <Segmented
          label={t('guide.tool')}
          value={tool}
          onChange={setTool}
          options={tools.map(value => ({ value, label: t(`guide.tools.${value}`) }))}
        />
      }
    >
      <CodeBlock shell={tool !== 'gradle' && tool !== 'maven' && tool !== 'pip'} className="bg-card">
        {installSnippet(tool, name, version)}
      </CodeBlock>
    </Section>
  )
}

function VersionRow({
  format,
  version,
  selected,
  onSelect,
  onDelete,
  scan,
}: {
  format: LibraryFormat
  version: LibraryVersion
  selected: boolean
  onSelect: () => void
  onDelete?: () => void
  /** What its dependencies are known to be vulnerable to. */
  scan?: React.ReactNode
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const filesId = `files-${version.version}`
  return (
    <li className={cn(selected && 'bg-muted/60')}>
      <div className="flex items-center gap-x-3 px-2 py-2 sm:px-3">
        <Button
          variant="ghost"
          size="icon-xs"
          onClick={() => setOpen(!open)}
          aria-expanded={open}
          aria-controls={filesId}
          aria-label={t('library.filesOf', { version: version.version })}
          className="text-muted-foreground"
        >
          <ChevronRight className={cn('transition-transform motion-reduce:transition-none', open && 'rotate-90')} />
        </Button>
        <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
          <button
            type="button"
            onClick={onSelect}
            aria-pressed={selected}
            title={t('library.useVersion', { version: version.version })}
            className="rounded-sm font-mono text-[13px] font-medium outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
          >
            {version.version}
          </button>
          {version.tags.map(tag =>
            format === 'cargo' && tag === 'yanked' ? (
              <span key={tag} title={t('library.yankedBody')}>
                <StatusBadge tone="warning">{t('library.yanked')}</StatusBadge>
              </span>
            ) : (
              <StatusBadge key={tag} tone={tag === 'latest' ? 'info' : 'neutral'}>
                {tag}
              </StatusBadge>
            ),
          )}
          {scan && <span className="ml-1 shrink-0">{scan}</span>}
        </span>
        <span className="hidden w-40 truncate text-right text-xs text-muted-foreground lg:block" title={version.created_by}>
          {version.created_by}
        </span>
        <span className="hidden w-20 text-right text-xs text-muted-foreground tabular-nums sm:block">
          {formatBytes(version.size_bytes)}
        </span>
        <Timestamp value={version.created_at} className="w-24 text-right text-xs text-muted-foreground" />
        {onDelete && (
          <RowAction label={t('library.deleteNamed', { version: version.version })} onClick={onDelete} destructive>
            <Trash2 />
          </RowAction>
        )}
      </div>
      {open && (
        <ul id={filesId} className="space-y-1 border-t border-dashed px-4 py-2.5 sm:pl-12">
          {version.files.map(file => (
            <li key={file.filename} className="flex items-center gap-3 text-xs">
              <code className="min-w-0 flex-1 truncate">{file.filename}</code>
              <span className="shrink-0 text-muted-foreground tabular-nums">{formatBytes(file.size_bytes)}</span>
              <CopyButton value={file.digest} label={t('library.copySha256')} />
            </li>
          ))}
        </ul>
      )}
    </li>
  )
}

export default function LibraryPage({ repo }: { repo: string }) {
  const { t } = useTranslation()
  const session = useSession()
  const invalidate = useInvalidate()
  const versions = usePackageVersions(repo)
  const [picked, setPicked] = useState<string | null>(null)
  const [toDelete, setToDelete] = useState<LibraryVersion | null>(null)
  // 404 when scanning is off: the column then does not exist.
  const scans = useScans({ name: repo, limit: 200 }, { enabled: session.isAdmin, pollWhileRunning: true })
  // Newest first: the first one found is a version's latest.
  const scanOf = (version: string) => scans.data?.scans.find(scan => scan.reference === version)

  const name = libraryName(repo) ?? repo
  const list = versions.data?.versions ?? []
  const yanked = (item: LibraryVersion) => versions.data?.format === 'cargo' && item.tags.includes('yanked')
  const live = list.filter(item => !yanked(item))
  // What an install without a version gets: npm's "latest", else the highest
  // stable version (the list is sorted, newest first).
  const latest =
    list.find(item => item.tags.includes('latest')) ??
    live.find(item => !isPrerelease(versions.data?.format ?? 'maven', item.version)) ??
    live[0] ??
    list[0]
  const current = list.find(item => item.version === picked) ?? latest

  if (versions.isError && isUnavailable(versions.error)) {
    return (
      <Page>
        <EmptyState heading icon={LibraryIcon} title={t('library.notFoundTitle')} description={t('library.notFoundBody', { name })}>
          <Button asChild variant="outline" size="sm">
            <Link to="/libraries">{t('library.back')}</Link>
          </Button>
        </EmptyState>
      </Page>
    )
  }

  async function handleDelete(version: LibraryVersion) {
    await deletePackageVersion(repo, version.version)
    setToDelete(null)
    toast.success(t('library.deleted', { name, version: version.version }))
    if (list.length === 1) navigate('/libraries')
    await invalidate(keys.packages, keys.stats)
  }

  return (
    <Page>
      <PageHeader
        title={
          <span className="font-mono text-lg wrap-break-word">
            <BreakableName>{name}</BreakableName>
          </span>
        }
        description={versions.data && t('library.summary', { count: list.length })}
        actions={versions.data && <StatusBadge>{t(`libraries.format_${versions.data.format}`)}</StatusBadge>}
      />

      {versions.data && current && (
        <InstallPanel format={versions.data.format} name={name} version={current.version} />
      )}

      <Section title={t('library.versions')} description={`${t('library.versionsBody')}${scans.data ? ` ${t(`library.scanBody_${versions.data?.format ?? 'maven'}`)}` : ''}`}>
        <QueryPanel query={versions}>
          {data => (
            <Panel>
              <ul className="divide-y">
                {data.versions.map(version => (
                  <VersionRow
                    key={version.version}
                    format={data.format}
                    version={version}
                    selected={version === current}
                    onSelect={() => setPicked(version.version)}
                    scan={
                      scans.data && (
                        <span className="inline-flex items-center gap-1">
                        <TagScanCell
                          repo={repo}
                          // A library is scanned by version: its digest changes as files arrive.
                          tag={{ tag: version.version, digest: version.version, scan: scanOf(version.version) }}
                          canScan
                        />
                        {scanOf(version.version)?.status === 'succeeded' && scanOf(version.version)?.error && (
                          <span title={t('library.partialScanBody')}>
                            <StatusBadge tone="warning">{t('library.partialScan')}</StatusBadge>
                          </span>
                        )}
                        </span>
                      )
                    }
                    onDelete={session.isAdmin ? () => setToDelete(version) : undefined}
                  />
                ))}
              </ul>
            </Panel>
          )}
        </QueryPanel>
      </Section>

      {toDelete && (
        <DeleteModal
          title={t('library.deleteTitle', { version: toDelete.version })}
          resourceName={toDelete.version}
          confirmLabel={t('library.deleteConfirm')}
          description={t('library.deleteBody', { name })}
          onConfirm={() => handleDelete(toDelete)}
          onCancel={() => setToDelete(null)}
        />
      )}
    </Page>
  )
}
