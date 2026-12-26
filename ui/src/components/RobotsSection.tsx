import { useState } from 'react'
import { Bot, Fingerprint, KeyRound, Pencil, Plus, Trash2, TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import {
  createRobot,
  deleteRobot,
  registryHost,
  rotateRobotSecret,
  updateRobot,
  type RobotIdentity,
  type RobotInfo,
  type RobotRole,
  type RobotWithSecret,
} from '@/api'
import { keys, useInvalidate, useRobots } from '@/lib/queries'
import {
  CodeBlock,
  Command,
  ConfirmDialog,
  CopyButton,
  EmptyState,
  Field,
  FormDialog,
  NativeSelect,
  Panel,
  QueryPanel,
  RoleBadge,
  RowAction,
  Section,
  splitList,
  StatusBadge,
  Timestamp,
} from '@/components/kit'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

const ROBOT_ROLES: RobotRole[] = ['pusher', 'reader']
const LIFETIMES = [30, 90, 365, 0] // days; 0 = never
const DEFAULT_LIFETIME = 90
const NAME_PATTERN = /^[a-z0-9]+(?:[._-][a-z0-9]+)*$/
const SOON_MS = 7 * 24 * 3600 * 1000

function LifetimeField({ value, onChange, hint }: { hint?: string; value: number; onChange: (days: number) => void }) {
  const { t } = useTranslation()
  return (
    <Field label={t('robots.expires')} hint={hint ?? t('robots.expiresHint')}>
      {ids => (
        <NativeSelect {...ids} value={value} onChange={e => onChange(Number(e.target.value))}>
          {LIFETIMES.map(days => (
            <option key={days} value={days}>
              {days === 0 ? t('robots.never') : t('robots.days', { count: days })}
            </option>
          ))}
        </NativeSelect>
      )}
    </Field>
  )
}

const GITHUB_ISSUER = 'https://token.actions.githubusercontent.com'
const GITHUB_REPOSITORY = /^[\w.-]+\/[\w.-]+$/

type SignIn = 'secret' | 'github' | 'oidc'

/** "azp=agent-deploy, groups=ci, groups=ops" → { azp: 'agent-deploy', groups: ['ci', 'ops'] }:
 *  a claim named twice accepts either value. */
function parseClaims(raw: string): Record<string, string | string[]> {
  const claims: Record<string, string[]> = {}
  for (const item of splitList(raw)) {
    const name = item.slice(0, item.indexOf('=')).trim()
    const value = item.slice(item.indexOf('=') + 1).trim()
    if (name && value) (claims[name] ??= []).push(value)
  }
  return Object.fromEntries(Object.entries(claims).map(([name, values]) => [name, oneOrMany(values)]))
}

/** The server takes one value as a string, several as a list. */
function oneOrMany(values: string[]): string | string[] {
  return values.length === 1 ? values[0] : values
}

function claimValues(value: string | string[] | undefined): string[] {
  if (value === undefined) return []
  return Array.isArray(value) ? value : [value]
}

/** The reverse of parseClaims, to edit a rule. */
function formatClaims(claims: Record<string, string | string[]>): string {
  return Object.entries(claims)
    .flatMap(([name, value]) => claimValues(value).map(v => `${name}=${v}`))
    .join(', ')
}

/** The GitHub part of a rule: repositories, and refs (empty: any). */
function githubIdentity(audience: string, repositories: string, refs: string): RobotIdentity {
  const repos = splitList(repositories)
  const refList = splitList(refs)
  return {
    issuer: GITHUB_ISSUER,
    audience,
    claims: { repository: oneOrMany(repos), ...(refList.length > 0 && { ref: oneOrMany(refList) }) },
  }
}

function githubOk(repositories: string): boolean {
  const repos = splitList(repositories)
  return repos.length > 0 && repos.every(repo => GITHUB_REPOSITORY.test(repo))
}

function CreateRobotDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (robot: RobotWithSecret) => void }) {
  const { t } = useTranslation()
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [role, setRole] = useState<RobotRole>('pusher')
  const [patterns, setPatterns] = useState('')
  const [lifetime, setLifetime] = useState(DEFAULT_LIFETIME)

  const [signIn, setSignIn] = useState<SignIn>('secret')
  const [audience, setAudience] = useState(window.location.origin)
  const [repository, setRepository] = useState('')
  const [ref, setRef] = useState('')
  const [issuer, setIssuer] = useState('')
  const [claims, setClaims] = useState('')

  const nameOk = NAME_PATTERN.test(name) && name.length <= 64
  let identity: RobotIdentity | undefined
  if (signIn === 'github') {
    identity = githubIdentity(audience, repository, ref)
  } else if (signIn === 'oidc') {
    identity = { issuer: issuer.trim(), audience, claims: parseClaims(claims) }
  }
  const identityOk =
    !identity ||
    (audience.trim() !== '' && (signIn === 'github' ? githubOk(repository) : issuer.trim() !== '' && Object.keys(identity.claims).length > 0))

  return (
    <FormDialog
      title={t('robots.new')}
      description={t(signIn === 'secret' ? 'robots.newIntro' : 'robots.newIntroIdentity')}
      submitLabel={t('robots.create')}
      onSubmit={async () => {
        onCreated(
          await createRobot({
            name,
            description: description.trim(),
            role,
            repo_patterns: splitList(patterns),
            expires_in_days: lifetime,
            identity,
          }),
        )
      }}
      onClose={onClose}
      canSubmit={nameOk && identityOk}
      wide
    >
      <Field label={t('robots.name')} hint={t('robots.nameHint', { username: `robot+${name || 'name'}` })}>
        {ids => (
          <Input
            {...ids}
            value={name}
            onChange={e => setName(e.target.value.toLowerCase())}
            placeholder="ci-team-a"
            className="font-mono"
            autoComplete="off"
            spellCheck={false}
            aria-invalid={name !== '' && !nameOk}
            required
          />
        )}
      </Field>
      <Field label={t('robots.descriptionField')} optional>
        {ids => (
          <Input {...ids} value={description} onChange={e => setDescription(e.target.value)} placeholder={t('robots.descriptionPlaceholder')} maxLength={200} />
        )}
      </Field>
      <Field label={t('access.role')} hint={t(`robots.roleHint_${role}`)}>
        {ids => (
          <NativeSelect {...ids} value={role} onChange={e => setRole(e.target.value as RobotRole)}>
            {ROBOT_ROLES.map(item => (
              <option key={item} value={item}>
                {t(`roles.${item}`)}
              </option>
            ))}
          </NativeSelect>
        )}
      </Field>
      <Field label={t('access.repositories')} hint={t('robots.repositoriesHint')} optional>
        {ids => <Input {...ids} value={patterns} onChange={e => setPatterns(e.target.value)} placeholder="team-a/*" className="font-mono" />}
      </Field>
      <Field label={t('robots.signIn')} hint={t(`robots.signInHint_${signIn}`)}>
        {ids => (
          <NativeSelect
            {...ids}
            value={signIn}
            onChange={e => {
              const next = e.target.value as SignIn
              setSignIn(next)
              // Nothing to leak: the account may outlive any secret.
              setLifetime(next === 'secret' ? DEFAULT_LIFETIME : 0)
            }}
          >
            <option value="secret">{t('robots.signIn_secret')}</option>
            <option value="github">{t('robots.signIn_github')}</option>
            <option value="oidc">{t('robots.signIn_oidc')}</option>
          </NativeSelect>
        )}
      </Field>
      {/* Next to the sign-in it depends on: an identity needs no expiry. */}
      <LifetimeField value={lifetime} onChange={setLifetime} hint={signIn === 'secret' ? undefined : t('robots.expiresHintIdentity')} />
      {signIn === 'github' && (
        <>
          <Field label={t('robots.githubRepository')} hint={t('robots.githubRepositoryHint')}>
            {ids => <Input {...ids} value={repository} onChange={e => setRepository(e.target.value)} placeholder="KGMA74/flowpay, KGMA74/thil-gate" className="font-mono" autoComplete="off" spellCheck={false} required />}
          </Field>
          <Field label={t('robots.githubRef')} hint={t('robots.githubRefHint')} optional>
            {ids => <Input {...ids} value={ref} onChange={e => setRef(e.target.value)} placeholder="refs/tags/v*" className="font-mono" autoComplete="off" spellCheck={false} />}
          </Field>
        </>
      )}
      {signIn === 'oidc' && (
        <>
          <Field label={t('robots.issuer')} hint={t('robots.issuerHint')}>
            {ids => <Input {...ids} type="url" value={issuer} onChange={e => setIssuer(e.target.value)} placeholder="https://thil.example.com/realms/main" className="font-mono" autoComplete="off" spellCheck={false} required />}
          </Field>
          <Field label={t('robots.claims')} hint={t('robots.claimsHint')}>
            {ids => <Input {...ids} value={claims} onChange={e => setClaims(e.target.value)} placeholder="azp=agent-deploy" className="font-mono" autoComplete="off" spellCheck={false} required />}
          </Field>
        </>
      )}
      {signIn !== 'secret' && (
        <Field label={t('robots.audience')} hint={t('robots.audienceHint')} className="sm:col-span-2">
          {ids => <Input {...ids} value={audience} onChange={e => setAudience(e.target.value)} className="font-mono" autoComplete="off" spellCheck={false} required />}
        </Field>
      )}
    </FormDialog>
  )
}

const KEEP_EXPIRY = -1

/** Everything but the name and the secret, which the robot's users already hold. */
function EditRobotDialog({ robot, onClose }: { robot: RobotInfo; onClose: () => void }) {
  const { t } = useTranslation()
  const invalidate = useInvalidate()
  const identity = robot.identity
  const github = identity?.issuer === GITHUB_ISSUER
  const [description, setDescription] = useState(robot.description)
  const [role, setRole] = useState<RobotRole>(robot.role)
  const [patterns, setPatterns] = useState(robot.repo_patterns.join(', '))
  const [lifetime, setLifetime] = useState(KEEP_EXPIRY)
  const [audience, setAudience] = useState(identity?.audience ?? '')
  const [repositories, setRepositories] = useState(claimValues(identity?.claims.repository).join(', '))
  const [refs, setRefs] = useState(claimValues(identity?.claims.ref).join(', '))
  const [issuer, setIssuer] = useState(identity?.issuer ?? '')
  const [claims, setClaims] = useState(identity ? formatClaims(identity.claims) : '')

  // Claims of a GitHub rule other than repository and ref are kept as they are.
  let next: RobotIdentity | undefined
  if (identity && github) {
    const rest = Object.fromEntries(Object.entries(identity.claims).filter(([name]) => name !== 'repository' && name !== 'ref'))
    const rule = githubIdentity(audience.trim(), repositories, refs)
    next = { ...rule, claims: { ...rest, ...rule.claims } }
  } else if (identity) {
    next = { issuer: issuer.trim(), audience: audience.trim(), claims: parseClaims(claims) }
  }
  const identityOk = !next || (next.audience !== '' && (github ? githubOk(repositories) : next.issuer !== '' && Object.keys(next.claims).length > 0))

  return (
    <FormDialog
      title={t('robots.editTitle', { name: robot.name })}
      description={t('robots.editIntro', { username: robot.username })}
      submitLabel={t('common.save')}
      onSubmit={async () => {
        await updateRobot(robot.id, {
          description: description.trim(),
          role,
          repo_patterns: splitList(patterns),
          ...(lifetime !== KEEP_EXPIRY && { expires_in_days: lifetime }),
          ...(next && { identity: next }),
        })
        toast.success(t('robots.saved', { name: robot.name }))
        await invalidate(keys.robots)
        onClose()
      }}
      onClose={onClose}
      canSubmit={identityOk}
      wide
    >
      <Field label={t('robots.descriptionField')} optional className="sm:col-span-2">
        {ids => <Input {...ids} value={description} onChange={e => setDescription(e.target.value)} placeholder={t('robots.descriptionPlaceholder')} maxLength={200} />}
      </Field>
      <Field label={t('access.role')} hint={t(`robots.roleHint_${role}`)}>
        {ids => (
          <NativeSelect {...ids} value={role} onChange={e => setRole(e.target.value as RobotRole)}>
            {ROBOT_ROLES.map(item => (
              <option key={item} value={item}>
                {t(`roles.${item}`)}
              </option>
            ))}
          </NativeSelect>
        )}
      </Field>
      <Field label={t('access.repositories')} hint={t('robots.repositoriesHint')} optional>
        {ids => <Input {...ids} value={patterns} onChange={e => setPatterns(e.target.value)} placeholder="team-a/*" className="font-mono" />}
      </Field>
      <Field label={t('robots.expires')} hint={t(identity ? 'robots.expiresHintIdentity' : 'robots.expiresHint')}>
        {ids => (
          <NativeSelect {...ids} value={lifetime} onChange={e => setLifetime(Number(e.target.value))}>
            <option value={KEEP_EXPIRY}>{robot.expires_at ? t('robots.expiresKeep', { date: new Date(robot.expires_at).toLocaleDateString() }) : t('robots.expiresKeepNever')}</option>
            {LIFETIMES.map(days => (
              <option key={days} value={days}>
                {days === 0 ? t('robots.never') : t('robots.days', { count: days })}
              </option>
            ))}
          </NativeSelect>
        )}
      </Field>
      {identity && (
        <Field label={t('robots.audience')} hint={t('robots.audienceHint')}>
          {ids => <Input {...ids} value={audience} onChange={e => setAudience(e.target.value)} className="font-mono" autoComplete="off" spellCheck={false} required />}
        </Field>
      )}
      {identity && github && (
        <>
          <Field label={t('robots.githubRepository')} hint={t('robots.githubRepositoryHint')}>
            {ids => <Input {...ids} value={repositories} onChange={e => setRepositories(e.target.value)} placeholder="KGMA74/flowpay, KGMA74/thil-gate" className="font-mono" autoComplete="off" spellCheck={false} required aria-invalid={!githubOk(repositories)} />}
          </Field>
          <Field label={t('robots.githubRef')} hint={t('robots.githubRefHint')} optional>
            {ids => <Input {...ids} value={refs} onChange={e => setRefs(e.target.value)} placeholder="refs/tags/v*" className="font-mono" autoComplete="off" spellCheck={false} />}
          </Field>
        </>
      )}
      {identity && !github && (
        <>
          <Field label={t('robots.issuer')} hint={t('robots.issuerHint')}>
            {ids => <Input {...ids} type="url" value={issuer} onChange={e => setIssuer(e.target.value)} className="font-mono" autoComplete="off" spellCheck={false} required />}
          </Field>
          <Field label={t('robots.claims')} hint={t('robots.claimsHint')}>
            {ids => <Input {...ids} value={claims} onChange={e => setClaims(e.target.value)} className="font-mono" autoComplete="off" spellCheck={false} required />}
          </Field>
        </>
      )}
    </FormDialog>
  )
}

/** What to paste once a robot without a secret exists. */
function IdentityDialog({ robot, identity, onClose }: { robot: RobotInfo; identity: RobotIdentity; onClose: () => void }) {
  const { t } = useTranslation()
  const host = registryHost()
  const github = identity.issuer === GITHUB_ISSUER
  const libraries = robot.repo_patterns.some(pattern => pattern.startsWith('pkg/'))
  return (
    <Dialog open onOpenChange={open => !open && onClose()}>
      <DialogContent className="min-w-0 sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{t('robots.identityTitle', { name: robot.name })}</DialogTitle>
          <DialogDescription>{t(github ? 'robots.identityGithub' : 'robots.identityOidc', { username: robot.username })}</DialogDescription>
        </DialogHeader>
        <div className="min-w-0 space-y-4 text-sm">
          {github ? (
            <CodeBlock>
              {libraries
                ? `permissions: { contents: read, id-token: write }
steps:
  - uses: actions/checkout@v4
  - uses: KGMA74/dockyard/.github/actions/publish@main
    with:
      format: gradle   # or maven, npm, pypi, cargo, composer, go
      username: ${robot.username}
      audience: ${identity.audience}`
                : `permissions: { contents: read, id-token: write }
steps:
  - run: |
      curl -sSf --get --data-urlencode "audience=${identity.audience}" \\
        -H "Authorization: Bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" "$ACTIONS_ID_TOKEN_REQUEST_URL" \\
        | jq -r .value | docker login ${host} -u '${robot.username}' --password-stdin`}
            </CodeBlock>
          ) : (
            <CodeBlock shell>{`TOKEN=$(curl -sSf ${identity.issuer.replace(/\/$/, '')}/protocol/openid-connect/token \\
  -d grant_type=client_credentials -d client_id="$CLIENT_ID" -d client_secret="$CLIENT_SECRET" | jq -r .access_token)
echo "$TOKEN" | docker login ${host} -u '${robot.username}' --password-stdin`}</CodeBlock>
          )}
        </div>
        <DialogFooter>
          <Button onClick={onClose}>{t('common.close')}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function RotateDialog({ robot, onClose, onRotated }: { robot: RobotInfo; onClose: () => void; onRotated: (robot: RobotWithSecret) => void }) {
  const { t } = useTranslation()
  const [lifetime, setLifetime] = useState(DEFAULT_LIFETIME)
  return (
    <FormDialog
      title={t('robots.rotateTitle', { name: robot.name })}
      description={t('robots.rotateBody')}
      submitLabel={t('robots.rotate')}
      onSubmit={async () => onRotated(await rotateRobotSecret(robot.id, lifetime))}
      onClose={onClose}
    >
      <LifetimeField value={lifetime} onChange={setLifetime} />
    </FormDialog>
  )
}

/** Shown once, right after creation or rotation: the only time the secret
 *  exists outside the CI system it is pasted into. */
function SecretDialog({ robot, secret, onClose }: { robot: RobotInfo; secret: string; onClose: () => void }) {
  const { t } = useTranslation()
  const host = registryHost()
  return (
    <Dialog open onOpenChange={open => !open && onClose()}>
      <DialogContent className="min-w-0 sm:max-w-xl" onInteractOutside={event => event.preventDefault()}>
        <DialogHeader>
          <DialogTitle>{t('robots.secretTitle', { name: robot.name })}</DialogTitle>
          <DialogDescription className="flex items-start gap-2">
            <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" />
            {t('robots.secretOnce')}
          </DialogDescription>
        </DialogHeader>
        {/* min-w-0: a grid child otherwise grows to fit the long commands. */}
        <div className="min-w-0 space-y-4 text-sm">
          <dl className="divide-y rounded-lg border">
            <div className="flex items-center justify-between gap-3 px-3 py-2">
              <dt className="text-muted-foreground">{t('fields.username')}</dt>
              <dd className="flex min-w-0 items-center gap-1">
                <code className="truncate text-xs">{robot.username}</code>
                <CopyButton value={robot.username} />
              </dd>
            </div>
            <div className="flex items-center justify-between gap-3 px-3 py-2">
              <dt className="text-muted-foreground">{t('robots.secret')}</dt>
              <dd className="flex min-w-0 items-center gap-1">
                <code className="truncate text-xs">{secret}</code>
                <CopyButton value={secret} label={t('robots.copySecret')} />
              </dd>
            </div>
          </dl>
          {robot.repo_patterns.some(pattern => pattern.startsWith('pkg/')) && (
            <div className="space-y-1.5">
              <p className="text-xs font-medium">{t('robots.useForLibraries')}</p>
              <CodeBlock shell>{`export DOCKYARD_USER='${robot.username}'\nexport DOCKYARD_TOKEN='${secret}'`}</CodeBlock>
            </div>
          )}
          <div className="space-y-1.5">
            <p className="text-xs font-medium">{t('robots.useInCi')}</p>
            <Command>{`echo "$DOCKYARD_TOKEN" | docker login ${host} -u '${robot.username}' --password-stdin`}</Command>
          </div>
          <div className="space-y-1.5">
            <p className="text-xs font-medium">{t('robots.useInKubernetes')}</p>
            <Command>{`kubectl create secret docker-registry dockyard-pull --docker-server=${host} --docker-username='${robot.username}' --docker-password="$DOCKYARD_TOKEN"`}</Command>
          </div>
        </div>
        <DialogFooter>
          <Button onClick={onClose}>{t('robots.done')}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function Expiry({ value }: { value: string | null }) {
  const { t } = useTranslation()
  // Read once per mount: "expired" does not need to flip while you look at it.
  const [now] = useState(() => Date.now())
  if (!value) return <span className="text-muted-foreground">{t('robots.never')}</span>
  const left = new Date(value).getTime() - now
  if (left <= 0) return <StatusBadge tone="danger">{t('robots.expired')}</StatusBadge>
  return (
    <span className="inline-flex items-center gap-1.5">
      {left < SOON_MS && <StatusBadge tone="warning">{t('robots.expiresSoon')}</StatusBadge>}
      <Timestamp value={value} className="text-muted-foreground" />
    </span>
  )
}

export default function RobotsSection() {
  const { t } = useTranslation()
  const robots = useRobots()
  const invalidate = useInvalidate()
  const [creating, setCreating] = useState(false)
  const [rotating, setRotating] = useState<RobotInfo | null>(null)
  const [editing, setEditing] = useState<RobotInfo | null>(null)
  const [deleting, setDeleting] = useState<RobotInfo | null>(null)
  const [revealed, setRevealed] = useState<RobotWithSecret | null>(null)

  async function reveal(robot: RobotWithSecret) {
    setCreating(false)
    setRotating(null)
    setRevealed(robot)
    await invalidate(keys.robots)
  }

  return (
    <Section
      id="robots"
      title={t('robots.title')}
      description={t('robots.description')}
      actions={
        <Button size="sm" variant="outline" onClick={() => setCreating(true)}>
          <Plus />
          {t('robots.new')}
        </Button>
      }
    >
      <QueryPanel
        query={robots}
        skeletonRows={2}
        isEmpty={data => data.length === 0}
        empty={<EmptyState compact icon={Bot} title={t('robots.emptyTitle')} description={t('robots.emptyBody')} />}
      >
        {data => (
          <Panel>
            <Table>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead className="px-4">{t('robots.name')}</TableHead>
                  <TableHead>{t('access.role')}</TableHead>
                  <TableHead className="hidden md:table-cell">{t('access.repositories')}</TableHead>
                  <TableHead className="hidden text-right sm:table-cell">{t('robots.lastUsed')}</TableHead>
                  <TableHead className="hidden text-right sm:table-cell">{t('robots.expires')}</TableHead>
                  <TableHead className="w-28 px-4" />
                </TableRow>
              </TableHeader>
              <TableBody>
                {data.map(robot => (
                  <TableRow key={robot.id}>
                    <TableCell className="max-w-64 px-4">
                      <span className="flex items-center gap-2">
                        <Bot className="size-4 shrink-0 text-muted-foreground" />
                        <span className="min-w-0">
                          <code className="block truncate text-xs font-medium">{robot.username}</code>
                          <span className="block text-xs text-muted-foreground sm:hidden">
                            {t('robots.expiresLabel')} <Expiry value={robot.expires_at} />
                          </span>
                          {robot.identity && (
                            <span className="block truncate text-xs text-muted-foreground" title={robot.identity.issuer}>
                              {Object.entries(robot.identity.claims)
                                .map(([claim, value]) => `${claim}=${claimValues(value).join(' | ')}`)
                                .join(', ')}
                            </span>
                          )}
                          {robot.description && (
                            <span className="block truncate text-xs text-muted-foreground" title={robot.description}>
                              {robot.description}
                            </span>
                          )}
                        </span>
                      </span>
                    </TableCell>
                    <TableCell>
                      <RoleBadge role={robot.role} />
                    </TableCell>
                    <TableCell className="hidden max-w-72 md:table-cell">
                      {robot.repo_patterns.length === 0 ? (
                        <span className="text-muted-foreground">{t('access.allRepositories')}</span>
                      ) : (
                        <span className="flex flex-wrap gap-1">
                          {robot.repo_patterns.map(pattern => (
                            <StatusBadge key={pattern} mono>
                              {pattern}
                            </StatusBadge>
                          ))}
                        </span>
                      )}
                    </TableCell>
                    <TableCell className="hidden text-right text-xs sm:table-cell">
                      {robot.last_used_at ? (
                        <Timestamp value={robot.last_used_at} className="text-muted-foreground" />
                      ) : (
                        <span className="text-muted-foreground">{t('robots.neverUsed')}</span>
                      )}
                    </TableCell>
                    <TableCell className="hidden text-right text-xs sm:table-cell">
                      <Expiry value={robot.expires_at} />
                    </TableCell>
                    <TableCell className="px-2 sm:px-4">
                      <span className="flex justify-end">
                        <RowAction label={t('robots.editNamed', { name: robot.name })} onClick={() => setEditing(robot)}>
                          <Pencil />
                        </RowAction>
                        {robot.identity ? (
                          <RowAction label={t('robots.identityNamed', { name: robot.name })} onClick={() => setRevealed(robot)}>
                            <Fingerprint />
                          </RowAction>
                        ) : (
                          <RowAction label={t('robots.rotateNamed', { name: robot.name })} onClick={() => setRotating(robot)}>
                            <KeyRound />
                          </RowAction>
                        )}
                        <RowAction label={t('robots.deleteNamed', { name: robot.name })} onClick={() => setDeleting(robot)} destructive>
                          <Trash2 />
                        </RowAction>
                      </span>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Panel>
        )}
      </QueryPanel>

      {creating && <CreateRobotDialog onClose={() => setCreating(false)} onCreated={reveal} />}
      {editing && <EditRobotDialog robot={editing} onClose={() => setEditing(null)} />}
      {rotating && <RotateDialog robot={rotating} onClose={() => setRotating(null)} onRotated={reveal} />}
      {revealed?.secret && <SecretDialog robot={revealed} secret={revealed.secret} onClose={() => setRevealed(null)} />}
      {revealed?.identity && <IdentityDialog robot={revealed} identity={revealed.identity} onClose={() => setRevealed(null)} />}
      {deleting && (
        <ConfirmDialog
          title={t('robots.deleteTitle', { name: deleting.name })}
          description={t('robots.deleteBody')}
          confirmLabel={t('robots.delete')}
          destructive
          onConfirm={async () => {
            await deleteRobot(deleting.id)
            toast.success(t('robots.deleted', { name: deleting.name }))
            setDeleting(null)
            await invalidate(keys.robots)
          }}
          onCancel={() => setDeleting(null)}
        />
      )}
    </Section>
  )
}
