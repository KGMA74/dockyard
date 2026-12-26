// Shared building blocks for every page of the console. Before this file each
// screen re-typed its own section header, status colours, copy button and
// "Loading…" paragraph — which is why no two of them quite matched.

import { Fragment, useId, useState } from 'react'
import { AlertCircle, Check, Copy, Loader2, RefreshCw, TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { ApiError } from '@/api'
import { formatDateTime, relativeTime, shortDigest } from '@/lib/format'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

// ── Layout ───────────────────────────────────────────────────────────────────

/** Pads a page's content and uses the width of large screens. Every page
 *  renders exactly one; pages of settings lay their sections out in columns
 *  there (see PageColumns) rather than stretch each control across. */
export function Page({ children, className }: { children: React.ReactNode; className?: string }) {
  return (
    <div className={cn('mx-auto w-full max-w-[140rem] space-y-8 px-4 py-6 sm:px-6 lg:px-8 lg:py-8', className)}>
      {children}
    </div>
  )
}

/** Side-by-side sections from `from` up, stacked below. Each child is a column. */
export function PageColumns({
  children,
  from = 'xl',
  className,
}: {
  children: React.ReactNode
  from?: 'xl' | '2xl'
  className?: string
}) {
  return (
    <div
      className={cn(
        'grid items-start gap-8 *:min-w-0',
        from === 'xl' ? 'xl:grid-cols-2 xl:gap-x-10' : '2xl:grid-cols-2 2xl:gap-x-10',
        className,
      )}
    >
      {children}
    </div>
  )
}

export function PageHeader({
  title,
  description,
  actions,
  eyebrow,
}: {
  title: React.ReactNode
  description?: React.ReactNode
  actions?: React.ReactNode
  eyebrow?: React.ReactNode
}) {
  return (
    <header className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <div className="min-w-0 space-y-1">
        {eyebrow && <div className="text-xs text-muted-foreground">{eyebrow}</div>}
        <h1 className="text-xl font-semibold tracking-tight text-balance">{title}</h1>
        {description && <p className="max-w-2xl text-sm text-muted-foreground text-pretty">{description}</p>}
      </div>
      {actions && <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div>}
    </header>
  )
}

/** A titled block within a page. `id` makes it linkable (#retention…). */
export function Section({
  title,
  description,
  actions,
  children,
  id,
}: {
  title: React.ReactNode
  description?: React.ReactNode
  actions?: React.ReactNode
  children: React.ReactNode
  id?: string
}) {
  return (
    <section id={id} className="scroll-mt-16 space-y-3">
      <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-2">
        <div className="min-w-0 space-y-1">
          {/* As tall as a button without a description: panels side by side
              start at the same height, whether or not one has an action. */}
          <h2 className={cn('text-sm font-semibold', !description && 'flex min-h-7 items-center')}>{title}</h2>
          {description && <p className="max-w-3xl text-sm text-muted-foreground text-pretty">{description}</p>}
        </div>
        {actions && <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div>}
      </div>
      {children}
    </section>
  )
}

/** Up to two letters for an account: "jane.doe@corp" → "JD", "admin" → "A". */
export function initialsOf(name: string): string {
  const words = name.split('@')[0].split(/[._\-\s]+/).filter(Boolean)
  const letters = words.length > 1 ? words[0][0] + words[1][0] : (words[0] ?? name).slice(0, 1)
  return letters.toUpperCase() || '?'
}

/** An account's picture (from single sign-on) or, without one or when it
 *  fails to load, its initials. */
export function UserAvatar({ name, picture, className }: { name: string; picture?: string; className?: string }) {
  const [failed, setFailed] = useState<string | null>(null)
  const showPicture = !!picture && failed !== picture
  return (
    <span
      className={cn(
        'relative flex size-6 shrink-0 items-center justify-center overflow-hidden rounded-full border bg-muted text-[10px] font-semibold text-foreground select-none',
        className,
      )}
      aria-hidden="true"
    >
      {showPicture ? (
        <img
          src={picture}
          alt=""
          referrerPolicy="no-referrer"
          loading="lazy"
          decoding="async"
          className="size-full object-cover"
          onError={() => setFailed(picture)}
        />
      ) : (
        initialsOf(name)
      )}
    </span>
  )
}

/** The bordered surface tables and lists sit on. */
export function Panel({ children, className }: { children: React.ReactNode; className?: string }) {
  return <div className={cn('overflow-hidden rounded-xl border bg-card text-card-foreground', className)}>{children}</div>
}

// ── Status ───────────────────────────────────────────────────────────────────

export type Tone = 'neutral' | 'info' | 'success' | 'warning' | 'danger'

// Colour lives in a small dot only; the chip itself stays neutral. Tinted pills
// everywhere turn a screen into confetti — here colour is rare, so it is read.
const TONE_DOT: Record<Tone, string | null> = {
  neutral: null,
  info: 'bg-primary',
  success: 'bg-success',
  warning: 'bg-warning',
  danger: 'bg-destructive',
}

const CHIP = 'inline-flex h-5 w-fit max-w-full shrink-0 items-center gap-1.5 whitespace-nowrap rounded-[5px] px-1.5 text-xs'

/** The one badge used for every state in the app, so "green" always means the
 *  same green. Colour is never the only signal: the label carries the state. */
export function StatusBadge({
  tone = 'neutral',
  children,
  className,
  mono,
}: {
  tone?: Tone
  children: React.ReactNode
  className?: string
  mono?: boolean
}) {
  const dot = TONE_DOT[tone]
  return (
    <span
      data-tone={tone}
      className={cn(
        CHIP,
        'border font-medium',
        dot ? 'text-foreground' : 'text-muted-foreground',
        mono && 'font-mono font-normal',
        className,
      )}
    >
      {dot && <span aria-hidden="true" className={cn('size-1.5 shrink-0 rounded-full', dot)} />}
      {children}
    </span>
  )
}

/** A tag is an identifier, not a state: set like inline code, no colour. */
export function TagBadge({ children, className }: { children: React.ReactNode; className?: string }) {
  return (
    <span className={cn(CHIP, 'bg-muted font-mono text-foreground', className)}>
      <span className="truncate">{children}</span>
    </span>
  )
}

export function RoleBadge({ role }: { role: string }) {
  const { t } = useTranslation()
  return <StatusBadge>{t(`roles.${role}`, role)}</StatusBadge>
}

// ── Copy ─────────────────────────────────────────────────────────────────────

async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    // Clipboard API needs a secure context; a registry reached over plain
    // HTTP by IP has none. Fall back to the legacy path.
    const area = document.createElement('textarea')
    area.value = text
    area.setAttribute('readonly', '')
    area.style.position = 'fixed'
    area.style.opacity = '0'
    document.body.appendChild(area)
    area.select()
    const ok = document.execCommand('copy')
    area.remove()
    return ok
  }
}

export function useCopy(): { copied: boolean; copy: (text: string) => void } {
  const { t } = useTranslation()
  const [copied, setCopied] = useState(false)
  function copy(text: string) {
    void copyText(text).then(ok => {
      if (!ok) {
        toast.error(t('kit.copyFailed'))
        return
      }
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    })
  }
  return { copied, copy }
}

export function CopyButton({
  value,
  label,
  className,
}: {
  value: string
  /** What is being copied, for the tooltip and screen readers. */
  label?: string
  className?: string
}) {
  const { t } = useTranslation()
  const { copied, copy } = useCopy()
  const text = copied ? t('kit.copied') : (label ?? t('kit.copy'))
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label={text}
          onClick={event => {
            event.stopPropagation()
            copy(value)
          }}
          className={cn('text-muted-foreground hover:text-foreground', className)}
        >
          {copied ? <Check className="text-success" /> : <Copy />}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{text}</TooltipContent>
    </Tooltip>
  )
}

/** A one-line shell command with a copy button — the thing people actually
 *  come to a registry UI for. */
export function Command({ children, className }: { children: string; className?: string }) {
  return (
    <div className={cn('flex items-center gap-2 rounded-lg border bg-muted/50 py-1 pr-1 pl-3', className)}>
      <span className="select-none font-mono text-xs text-muted-foreground/70" aria-hidden="true">
        $
      </span>
      <code className="min-w-0 flex-1 overflow-x-auto whitespace-nowrap py-1 text-xs [scrollbar-width:none]">
        {children}
      </code>
      <CopyButton value={children} />
    </div>
  )
}

/** A file or a longer script to paste, with its name and a copy button. */
export function CodeBlock({
  children,
  file,
  shell,
  className,
}: {
  children: string
  /** Name of the file it goes in. */
  file?: string
  /** Commands to run rather than a file: each line gets a prompt. */
  shell?: boolean
  className?: string
}) {
  return (
    <figure className={cn('overflow-hidden rounded-lg border bg-muted/50', className)}>
      {file && (
        <figcaption className="flex items-center justify-between gap-2 border-b py-1 pr-1 pl-3">
          <code className="truncate text-xs text-muted-foreground">{file}</code>
          <CopyButton value={children} />
        </figcaption>
      )}
      <div className="flex items-start gap-2 py-1 pr-1 pl-3">
        <pre tabIndex={0} className="min-w-0 flex-1 overflow-x-auto py-1.5 text-xs leading-relaxed outline-none focus-visible:underline">
          {shell
            ? children.split('\n').map((line, index) => (
                <span key={index} className="block">
                  <span className="text-muted-foreground/70 select-none" aria-hidden="true">
                    ${' '}
                  </span>
                  {line}
                </span>
              ))
            : children}
        </pre>
        {!file && <CopyButton value={children} />}
      </div>
    </figure>
  )
}

/** Picks one of a few options in place: a view, a tool, a direction. */
export function Segmented<T extends string>({
  label,
  value,
  onChange,
  options,
  className,
}: {
  /** What is being chosen, for screen readers. */
  label: string
  value: T
  onChange: (value: T) => void
  options: { value: T; label: string }[]
  className?: string
}) {
  if (options.length < 2) return null
  return (
    <div role="group" aria-label={label} className={cn('flex w-fit flex-wrap rounded-lg border bg-card p-0.5 text-xs', className)}>
      {options.map(option => (
        <button
          key={option.value}
          type="button"
          aria-pressed={value === option.value}
          onClick={() => onChange(option.value)}
          className={cn(
            'rounded-md px-2.5 py-1 font-medium outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring',
            value === option.value ? 'bg-muted text-foreground' : 'text-muted-foreground hover:text-foreground',
          )}
        >
          {option.label}
        </button>
      ))}
    </div>
  )
}

/** A name that wraps after its separators (`/`, `:`, `.`, `-`) rather than in
 *  the middle of a word or of a version number. */
export function BreakableName({ children }: { children: string }) {
  return (children.match(/(?:[^/:.-]|\.(?=\d))+(?:[/:-]|\.(?!\d))*|[/:.-]+/g) ?? []).map((part, index) => (
    <Fragment key={index}>
      {index > 0 && <wbr />}
      {part}
    </Fragment>
  ))
}

/** `group:artifact` or `@scope/name` with the owner dimmed, so the library
 *  itself stands out in a list that shares the same prefix. */
export function LibraryName({ name }: { name: string }) {
  const cut = Math.max(name.lastIndexOf(':'), name.lastIndexOf('/')) + 1
  return (
    <span className="min-w-0 font-mono text-[13px] wrap-break-word whitespace-normal">
      {cut > 0 && (
        <span className="text-muted-foreground">
          <BreakableName>{name.slice(0, cut)}</BreakableName>
        </span>
      )}
      <wbr />
      <span className="font-medium">
        <BreakableName>{name.slice(cut)}</BreakableName>
      </span>
    </span>
  )
}

/** A digest shortened for display, full value on hover, one click to copy. */
export function Digest({ value, className }: { value: string; className?: string }) {
  const { t } = useTranslation()
  if (!value) return <span className="text-muted-foreground">—</span>
  return (
    <span className={cn('inline-flex items-center gap-0.5', className)}>
      <Tooltip>
        <TooltipTrigger asChild>
          <code className="text-xs text-muted-foreground">{shortDigest(value)}</code>
        </TooltipTrigger>
        <TooltipContent className="font-mono">{value}</TooltipContent>
      </Tooltip>
      <CopyButton value={value} label={t('kit.copyDigest')} />
    </span>
  )
}

/** Relative time with the absolute timestamp on hover. */
export function Timestamp({ value, className }: { value?: string | null; className?: string }) {
  if (!value) return <span className={cn('text-muted-foreground', className)}>—</span>
  // SQLite timestamps come back without a zone; they are UTC.
  const iso = /[zZ]|[+-]\d\d:?\d\d$/.test(value) ? value : value + 'Z'
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <time dateTime={iso} className={cn('whitespace-nowrap', className)}>
          {relativeTime(iso)}
        </time>
      </TooltipTrigger>
      <TooltipContent>{formatDateTime(iso)}</TooltipContent>
    </Tooltip>
  )
}

// ── Empty / loading / error ──────────────────────────────────────────────────

export function EmptyState({
  icon: Icon,
  title,
  description,
  children,
  className,
  compact,
  heading,
}: {
  icon?: React.ComponentType<{ className?: string; strokeWidth?: number }>
  title: React.ReactNode
  description?: React.ReactNode
  children?: React.ReactNode
  className?: string
  /** One line, for a section among others: an empty list should not take
   *  more room than a full one. */
  compact?: boolean
  /** The whole page is this message: its title is the page's heading. */
  heading?: boolean
}) {
  if (compact) {
    return (
      <div className={cn('flex items-start gap-3 px-4 py-3.5', className)}>
        {Icon && <Icon className="mt-0.5 size-4 shrink-0 text-muted-foreground" strokeWidth={1.5} />}
        <div className="min-w-0 space-y-0.5">
          <p className="text-sm font-medium">{title}</p>
          {description && <p className="text-sm text-muted-foreground text-pretty">{description}</p>}
          {children}
        </div>
      </div>
    )
  }
  const Title = heading ? 'h1' : 'p'
  return (
    <div className={cn('flex flex-col items-center gap-3 px-6 py-12 text-center', className)}>
      {Icon && (
        <div className="flex size-10 items-center justify-center rounded-xl border bg-muted/50">
          <Icon className="size-5 text-muted-foreground" strokeWidth={1.5} />
        </div>
      )}
      <div className="space-y-1">
        <Title className="text-sm font-medium">{title}</Title>
        {description && <p className="mx-auto max-w-md text-sm text-muted-foreground text-pretty">{description}</p>}
      </div>
      {children}
    </div>
  )
}

export function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.message ? error.message : fallback
}

/** True for "this feature is off / not yours" responses, as opposed to a
 *  real failure: the section explains itself instead of showing an error. */
export function isUnavailable(error: unknown): boolean {
  return error instanceof ApiError && [403, 404, 501].includes(error.status)
}

export function ErrorState({
  error,
  onRetry,
  className,
}: {
  error: unknown
  onRetry?: () => void
  className?: string
}) {
  const { t } = useTranslation()
  return (
    <div role="alert" className={cn('flex flex-col items-center gap-3 px-6 py-10 text-center', className)}>
      <AlertCircle className="size-6 text-destructive" strokeWidth={1.5} />
      <div className="space-y-1">
        <p className="text-sm font-medium">{t('kit.loadFailed')}</p>
        <p className="mx-auto max-w-md text-sm text-muted-foreground">{errorMessage(error, t('kit.unknownError'))}</p>
      </div>
      {onRetry && (
        <Button variant="outline" size="sm" onClick={onRetry}>
          <RefreshCw />
          {t('kit.retry')}
        </Button>
      )}
    </div>
  )
}

/** Explains why a whole feature is absent (disabled by config, proxy mode…). */
export function Unavailable({ title, children }: { title: React.ReactNode; children?: React.ReactNode }) {
  return (
    <Panel className="border-dashed bg-transparent">
      <div className="px-4 py-5 text-sm">
        <p className="font-medium">{title}</p>
        {children && <p className="mt-1 text-muted-foreground text-pretty">{children}</p>}
      </div>
    </Panel>
  )
}

export function TableSkeleton({ rows = 4 }: { rows?: number }) {
  return (
    <div className="divide-y" aria-busy="true">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex items-center gap-4 px-4 py-3">
          <Skeleton className="h-4 w-1/3" />
          <Skeleton className="h-4 w-16" />
          <Skeleton className="ml-auto h-4 w-24" />
        </div>
      ))}
    </div>
  )
}

export function Spinner({ className }: { className?: string }) {
  return <Loader2 className={cn('size-4 animate-spin', className)} aria-hidden="true" />
}

// ── Forms ────────────────────────────────────────────────────────────────────

/** A labelled form control with optional help text. Placeholder-as-label
 *  forms are unusable once you have typed something — every field gets a
 *  real, persistent label. */
export function Field({
  label,
  hint,
  children,
  className,
  optional,
}: {
  label: string
  hint?: React.ReactNode
  /** Render prop receiving the ids to wire onto the control. */
  children: (ids: { id: string; 'aria-describedby'?: string }) => React.ReactNode
  className?: string
  optional?: boolean
}) {
  const { t } = useTranslation()
  const id = useId()
  const hintId = hint ? `${id}-hint` : undefined
  return (
    <div className={cn('space-y-1.5', className)}>
      <Label htmlFor={id} className="text-xs">
        {label}
        {optional && <span className="font-normal text-muted-foreground">{t('kit.optional')}</span>}
      </Label>
      {children({ id, 'aria-describedby': hintId })}
      {hint && (
        <p id={hintId} className="text-xs text-muted-foreground text-pretty">
          {hint}
        </p>
      )}
    </div>
  )
}

/** Native <select> styled like the other inputs. Native on purpose: it is
 *  the most accessible option list there is, and these lists are tiny. */
export function NativeSelect({ className, ...props }: React.ComponentProps<'select'>) {
  return (
    <select
      className={cn(
        'h-8 w-full rounded-lg border border-input bg-transparent px-2 text-sm outline-none transition-colors focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:opacity-50 dark:bg-input/30',
        className,
      )}
      {...props}
    />
  )
}

/** An on/off setting that applies immediately (no Save button). */
export function Switch({
  checked,
  onCheckedChange,
  disabled,
  ...props
}: {
  checked: boolean
  onCheckedChange: (checked: boolean) => void
  disabled?: boolean
} & Omit<React.ComponentProps<'button'>, 'onClick' | 'role' | 'type'>) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      disabled={disabled}
      onClick={() => onCheckedChange(!checked)}
      className={cn(
        'relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border border-transparent transition-colors outline-none focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50',
        checked ? 'bg-primary' : 'bg-input dark:bg-input/80',
      )}
      {...props}
    >
      <span
        className={cn(
          'pointer-events-none block size-4 rounded-full bg-background shadow-sm transition-transform',
          checked ? 'translate-x-4' : 'translate-x-0.5',
        )}
      />
    </button>
  )
}

export function Checkbox({ className, ...props }: Omit<React.ComponentProps<'input'>, 'type'>) {
  return <input type="checkbox" className={cn('size-3.5 cursor-pointer accent-primary', className)} {...props} />
}

// ── Confirmation ─────────────────────────────────────────────────────────────

/** Replaces window.confirm(): states what will happen, names the action on
 *  the button, and keeps the dialog open with the error if the action fails. */
export function ConfirmDialog({
  title,
  description,
  confirmLabel,
  destructive,
  onConfirm,
  onCancel,
}: {
  title: string
  description: React.ReactNode
  confirmLabel: string
  destructive?: boolean
  onConfirm: () => Promise<unknown>
  onCancel: () => void
}) {
  const { t } = useTranslation()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function confirm() {
    setBusy(true)
    setError('')
    try {
      await onConfirm()
    } catch (err) {
      setError(errorMessage(err, t('kit.unknownError')))
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={open => !open && !busy && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <div className="flex items-start gap-3">
            {destructive && (
              <div className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg border border-destructive/20 bg-destructive/10">
                <TriangleAlert className="size-4 text-destructive" />
              </div>
            )}
            <div className="space-y-1.5">
              <DialogTitle className="text-sm">{title}</DialogTitle>
              <DialogDescription>{description}</DialogDescription>
            </div>
          </div>
        </DialogHeader>
        {error && (
          <p role="alert" className="text-xs text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="ghost" onClick={onCancel} disabled={busy}>
            {t('common.cancel')}
          </Button>
          <Button
            onClick={confirm}
            disabled={busy}
            className={destructive ? 'bg-destructive text-white hover:bg-destructive/90' : undefined}
          >
            {busy && <Spinner />}
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** Dense key/value rows (registry status, image facts). */
export function Facts({ children, className }: { children: React.ReactNode; className?: string }) {
  return <dl className={cn('divide-y text-sm', className)}>{children}</dl>
}

export function Fact({ label, children }: { label: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-4 px-4 py-2.5">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 truncate text-right">{children}</dd>
    </div>
  )
}

/** A create/edit form in a dialog. Owns the busy and error state so a failed
 *  submit keeps the dialog — and what was typed — on screen, with the reason. */
export function FormDialog({
  title,
  description,
  submitLabel,
  onSubmit,
  onClose,
  children,
  className,
  canSubmit = true,
  wide = false,
}: {
  title: string
  description?: React.ReactNode
  submitLabel: string
  onSubmit: () => Promise<unknown>
  onClose: () => void
  children: React.ReactNode
  className?: string
  canSubmit?: boolean
  /** A form with many fields: a wider dialog, fields side by side. A field
   *  that needs the whole width takes className="sm:col-span-2". */
  wide?: boolean
}) {
  const { t } = useTranslation()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function submit(event: React.FormEvent) {
    event.preventDefault()
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await onSubmit()
    } catch (err) {
      setError(errorMessage(err, t('kit.unknownError')))
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={open => !open && !busy && onClose()}>
      {/* The title and the buttons stay put; only the fields scroll. Centred,
          a long form would otherwise lose both off a short screen. */}
      <DialogContent
        data-testid="form-dialog"
        className={cn('flex max-h-[min(85dvh,calc(100dvh-2rem))] flex-col overflow-hidden', wide ? 'sm:max-w-2xl' : 'sm:max-w-md', className)}
      >
        <form onSubmit={submit} className="flex min-h-0 flex-1 flex-col gap-4">
          <DialogHeader className="shrink-0 pr-6">
            <DialogTitle className="text-sm">{title}</DialogTitle>
            {description && <DialogDescription className="text-pretty">{description}</DialogDescription>}
          </DialogHeader>
          {/* -mx/px: focus rings are not clipped by the scroll box. */}
          <div data-testid="form-dialog-body" className="-mx-4 min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-0.5">
            <div className={cn('grid gap-3', wide && 'sm:grid-cols-2 sm:items-start sm:gap-x-4')}>{children}</div>
            {error && (
              <p role="alert" className="mt-3 rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive">
                {error}
              </p>
            )}
          </div>
          <DialogFooter className="shrink-0">
            <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" disabled={busy || !canSubmit}>
              {busy && <Spinner />}
              {submitLabel}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/** Splits "a, b ,c" into trimmed, non-empty items. */
export function splitList(raw: string): string[] {
  return raw
    .split(/[,\n]/)
    .map(item => item.trim())
    .filter(Boolean)
}

/** Renders the four states every list has — loading, unavailable, failed,
 *  empty — so each section only writes its happy path. */
export function QueryPanel<T>({
  query,
  unavailable,
  isEmpty,
  empty,
  children,
  skeletonRows = 3,
}: {
  query: { isPending: boolean; isError: boolean; error: unknown; data: T | undefined; refetch: () => unknown }
  /** Shown instead of an error when the feature is off or not permitted. */
  unavailable?: { title: React.ReactNode; body?: React.ReactNode }
  isEmpty?: (data: T) => boolean
  empty?: React.ReactNode
  children: (data: T) => React.ReactNode
  skeletonRows?: number
}) {
  if (query.isPending) {
    return (
      <Panel>
        <TableSkeleton rows={skeletonRows} />
      </Panel>
    )
  }
  if (query.isError) {
    if (unavailable && isUnavailable(query.error)) {
      return <Unavailable title={unavailable.title}>{unavailable.body}</Unavailable>
    }
    return (
      <Panel>
        <ErrorState error={query.error} onRetry={() => query.refetch()} />
      </Panel>
    )
  }
  const data = query.data as T
  if (empty && isEmpty?.(data)) return <Panel>{empty}</Panel>
  return <>{children(data)}</>
}

/** The rest of a long list, on demand, as the last row of its panel. */
export function ShowMore({ hidden, onClick }: { hidden: number; onClick: () => void }) {
  const { t } = useTranslation()
  if (hidden <= 0) return null
  return (
    <button
      type="button"
      onClick={onClick}
      className="w-full border-t px-4 py-2.5 text-left text-xs font-medium text-muted-foreground outline-none transition-colors hover:bg-muted/50 hover:text-foreground focus-visible:bg-muted/50"
    >
      {t('kit.showMore', { count: hidden })}
    </button>
  )
}

/** Icon-only row action with an accessible name and a tooltip. */
export function RowAction({
  label,
  onClick,
  children,
  destructive,
  disabled,
}: {
  label: string
  onClick: () => void
  children: React.ReactNode
  destructive?: boolean
  disabled?: boolean
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={label}
          onClick={onClick}
          disabled={disabled}
          className={cn(
            'text-muted-foreground',
            destructive ? 'hover:bg-destructive/10 hover:text-destructive' : 'hover:text-foreground',
          )}
        >
          {children}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}
