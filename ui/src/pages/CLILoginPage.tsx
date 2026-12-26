import { useEffect, useState, type SubmitEvent } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { CircleCheck, CircleX, Terminal } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { ApiError, decideCLILogin, getCLILogin } from '@/api'
import { DockyardMark } from '@/components/Logo'
import { Spinner } from '@/components/kit'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { relativeTime } from '@/lib/format'
import { navigate, useLocation } from '@/lib/router'
import { useSession } from '@/lib/session'
import { LanguageSwitcher } from '../i18nSwitcher'
import { ThemeSwitcher } from '../theme'

/** Where `dockyard-cli login` sends the browser: the signed-in account lets
 *  the machine showing the same code in, or not. */
export default function CLILoginPage() {
  const { t } = useTranslation()
  const code = useLocation().query.get('code') ?? ''
  useEffect(() => {
    document.title = `${t('cliLogin.enterTitle')} · Dockyard`
  }, [t])
  return (
    <main className="relative flex min-h-screen items-center justify-center bg-muted/40 p-4 dark:bg-background">
      <div className="absolute top-4 right-4 flex gap-2">
        <div className="w-20">
          <LanguageSwitcher />
        </div>
        <div className="w-28">
          <ThemeSwitcher />
        </div>
      </div>
      <div className="w-full max-w-sm">
        <div className="mb-6 flex items-center gap-3">
          <DockyardMark className="size-6 text-foreground" />
          <span className="font-semibold tracking-tight">Dockyard</span>
        </div>
        <Card className="[--card-spacing:--spacing(7)]">
          <CardContent>{code ? <Request key={code} code={code} /> : <CodeForm />}</CardContent>
        </Card>
      </div>
    </main>
  )
}

/** For a machine without a browser: the address is opened elsewhere, and the
 *  code may have to be typed. */
function CodeForm({ error }: { error?: string }) {
  const { t } = useTranslation()
  const [value, setValue] = useState('')
  function submit(e: SubmitEvent) {
    e.preventDefault()
    navigate(`/cli?code=${encodeURIComponent(value.trim())}`)
  }
  return (
    <form onSubmit={submit} className="space-y-5">
      <div className="space-y-1.5">
        <h1 className="text-lg font-semibold tracking-tight">{t('cliLogin.enterTitle')}</h1>
        <p className="text-sm text-muted-foreground">{t('cliLogin.enterBody')}</p>
      </div>
      <div className="space-y-1.5">
        <Label htmlFor="cli-code">{t('cliLogin.code')}</Label>
        <Input
          id="cli-code"
          value={value}
          onChange={e => setValue(e.target.value)}
          placeholder="XXXX-XXXX"
          className="font-mono uppercase"
          autoComplete="off"
          autoCapitalize="characters"
          spellCheck={false}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? 'cli-code-error' : undefined}
          autoFocus
          required
        />
        {error && (
          <p id="cli-code-error" className="text-sm text-destructive" role="alert">
            {error}
          </p>
        )}
      </div>
      <Button type="submit" size="lg" className="w-full">
        {t('cliLogin.continue')}
      </Button>
    </form>
  )
}

function Request({ code }: { code: string }) {
  const { t } = useTranslation()
  const { username } = useSession()
  const request = useQuery({ queryKey: ['cli-login', code], queryFn: () => getCLILogin(code), retry: false, staleTime: Infinity })
  const decision = useMutation({ mutationFn: (approve: boolean) => decideCLILogin(code, approve) })

  if (request.isPending) {
    return (
      <p className="flex items-center justify-center gap-2 py-8 text-sm text-muted-foreground" role="status">
        <Spinner />
        {t('common.loading')}
      </p>
    )
  }
  const failed = request.error ?? decision.error
  if (failed) {
    const gone = failed instanceof ApiError && failed.status === 404
    return <CodeForm error={gone ? t('cliLogin.notFound') : t('login.unreachable')} />
  }
  if (decision.isSuccess) {
    const Icon = decision.variables ? CircleCheck : CircleX
    return (
      <div className="space-y-3 py-4 text-center" role="status">
        <Icon className={decision.variables ? 'mx-auto size-8 text-success' : 'mx-auto size-8 text-muted-foreground'} strokeWidth={1.5} />
        <h1 className="text-lg font-semibold tracking-tight">{t(decision.variables ? 'cliLogin.approved' : 'cliLogin.refused')}</h1>
        <p className="text-sm text-muted-foreground">{t(decision.variables ? 'cliLogin.approvedBody' : 'cliLogin.refusedBody')}</p>
      </div>
    )
  }
  const data = request.data!
  return (
    <div className="space-y-5">
      <div className="space-y-1.5">
        <h1 className="text-lg font-semibold tracking-tight">{t('cliLogin.title')}</h1>
        <p className="text-sm text-muted-foreground">{t('cliLogin.body')}</p>
      </div>
      <p className="rounded-md border bg-muted/50 py-4 text-center font-mono text-2xl font-semibold tracking-widest">{data.user_code}</p>
      <dl className="space-y-2 text-sm">
        <Fact label={t('cliLogin.machine')}>
          <Terminal className="size-3.5 shrink-0 text-muted-foreground" />
          <span className="truncate">{data.client || '—'}</span>
        </Fact>
        <Fact label={t('cliLogin.address')}>{data.ip}</Fact>
        <Fact label={t('cliLogin.requested')}>{relativeTime(data.created_at)}</Fact>
        <Fact label={t('cliLogin.account')}>
          <span className="truncate">{username}</span>
        </Fact>
      </dl>
      <p className="text-sm text-muted-foreground">{t('cliLogin.warning')}</p>
      <div className="grid grid-cols-2 gap-2">
        <Button variant="outline" size="lg" disabled={decision.isPending} onClick={() => decision.mutate(false)}>
          {t('cliLogin.refuse')}
        </Button>
        <Button size="lg" disabled={decision.isPending} onClick={() => decision.mutate(true)}>
          {decision.isPending && <Spinner />}
          {t('cliLogin.approve')}
        </Button>
      </div>
    </div>
  )
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-4">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd className="flex min-w-0 items-center gap-1.5 font-medium">{children}</dd>
    </div>
  )
}
