import { useMemo } from 'react'
import { Library as LibraryIcon, RefreshCw, Search, SearchX } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { formatBytes } from '@/lib/format'
import { FORMATS, type LibraryFormat } from '@/lib/libraries'
import { usePackages } from '@/lib/queries'
import { Link, libraryHref, setQueryParam, useLocation } from '@/lib/router'
import { useSession } from '@/lib/session'
import { cn } from '@/lib/utils'
import {
  CodeBlock,
  EmptyState,
  ErrorState,
  LibraryName,
  Page,
  PageHeader,
  Panel,
  Section,
  Segmented,
  StatusBadge,
  TableSkeleton,
  TagBadge,
  Timestamp,
} from '@/components/kit'
import LibraryGuide from '@/components/LibraryGuide'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

type FormatFilter = 'all' | LibraryFormat

const ENABLE = `PACKAGES_ENABLED=true
PACKAGES_PUBLIC_URL=${window.location.origin}`

export default function LibrariesPage() {
  const { t } = useTranslation()
  const session = useSession()
  const { query } = useLocation()
  const libraries = usePackages()

  const search = query.get('q') ?? ''
  const format = (FORMATS.some(value => value === query.get('format')) ? query.get('format') : 'all') as FormatFilter
  const all = useMemo(() => libraries.data?.packages ?? [], [libraries.data])
  const shown = useMemo(() => {
    const needle = search.trim().toLowerCase()
    return all.filter(
      library => (format === 'all' || library.format === format) && library.name.toLowerCase().includes(needle),
    )
  }, [all, search, format])

  if (libraries.data && !libraries.data.enabled) {
    return (
      <Page>
        <PageHeader title={t('libraries.title')} description={t('libraries.description')} />
        <Panel>
          <EmptyState
            icon={LibraryIcon}
            title={t('libraries.offTitle')}
            description={session.isAdmin ? t('libraries.offBodyAdmin') : t('libraries.offBody')}
          >
            {session.isAdmin && <CodeBlock className="w-full max-w-lg text-left">{ENABLE}</CodeBlock>}
          </EmptyState>
        </Panel>
      </Page>
    )
  }

  return (
    <Page>
      <PageHeader
        title={t('libraries.title')}
        description={t('libraries.description')}
        actions={
          <Button variant="outline" size="sm" onClick={() => libraries.refetch()} disabled={libraries.isFetching}>
            <RefreshCw className={cn(libraries.isFetching && 'animate-spin')} />
            {t('kit.refresh')}
          </Button>
        }
      />

      <div className="space-y-3">
        {all.length > 0 && (
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-56 flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                type="search"
                value={search}
                onChange={event => setQueryParam('q', event.target.value, { replace: true })}
                placeholder={t('libraries.filter')}
                aria-label={t('libraries.filter')}
                className="bg-card pl-8"
              />
            </div>
            <Segmented
              label={t('libraries.format')}
              value={format}
              onChange={value => setQueryParam('format', value === 'all' ? null : value, { replace: true })}
              options={(['all', ...FORMATS] as const).map(value => ({ value, label: t(`libraries.format_${value}`) }))}
            />
          </div>
        )}
        <Panel>
          {libraries.isPending ? (
            <TableSkeleton rows={4} />
          ) : libraries.isError ? (
            <ErrorState error={libraries.error} onRetry={() => libraries.refetch()} />
          ) : all.length === 0 ? (
            <EmptyState
              icon={LibraryIcon}
              title={t('libraries.emptyTitle')}
              description={session.canPush ? t('libraries.emptyBody') : t('libraries.emptyBodyReader')}
            />
          ) : shown.length === 0 ? (
            <EmptyState icon={SearchX} title={t('libraries.noMatch')}>
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  setQueryParam('q', null, { replace: true })
                  setQueryParam('format', null, { replace: true })
                }}
              >
                {t('images.clearFilter')}
              </Button>
            </EmptyState>
          ) : (
            <Table>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead className="px-4">{t('libraries.library')}</TableHead>
                  <TableHead className="hidden w-24 md:table-cell">{t('libraries.format')}</TableHead>
                  <TableHead className="w-40">{t('libraries.latest')}</TableHead>
                  <TableHead className="hidden w-24 text-right sm:table-cell">{t('libraries.versions')}</TableHead>
                  <TableHead className="hidden w-28 text-right md:table-cell">{t('columns.size')}</TableHead>
                  <TableHead className="hidden w-40 px-4 text-right sm:table-cell">{t('libraries.published')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {shown.map(library => (
                  <TableRow key={library.repo}>
                    <TableCell className="max-w-0 px-4">
                      <Link
                        to={libraryHref(library.repo)}
                        className="flex min-w-0 rounded-sm py-1 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
                      >
                        <LibraryName name={library.name} />
                      </Link>
                      {/* The column is hidden on phones, and two formats can share a name. */}
                      <span className="block pb-1 text-xs text-muted-foreground md:hidden">
                        {t(`libraries.format_${library.format}`)}
                      </span>
                    </TableCell>
                    <TableCell className="hidden md:table-cell">
                      <StatusBadge>{t(`libraries.format_${library.format}`)}</StatusBadge>
                    </TableCell>
                    <TableCell>
                      <TagBadge>{library.latest}</TagBadge>
                    </TableCell>
                    <TableCell className="hidden text-right text-muted-foreground sm:table-cell">{library.versions}</TableCell>
                    <TableCell className="hidden text-right text-muted-foreground md:table-cell">
                      {formatBytes(library.size_bytes)}
                    </TableCell>
                    <TableCell className="hidden px-4 text-right text-xs text-muted-foreground sm:table-cell">
                      <Timestamp value={library.updated_at} />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </Panel>
      </div>

      <Section id="guide" title={t('guide.title')} description={t('guide.description')}>
        <Panel className="p-4 sm:p-5">
          <LibraryGuide />
        </Panel>
      </Section>
    </Page>
  )
}
