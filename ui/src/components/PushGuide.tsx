import { useState } from 'react'
import { TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { registryHost, registryIsInsecure } from '@/api'
import { useSession } from '@/lib/session'
import { cn } from '@/lib/utils'
import { Command, Segmented } from './kit'

type Direction = 'push' | 'pull'

/** Namespace to suggest in examples: the account's own prefix when it is
 *  restricted to one ("team-a/*" → "team-a"), a neutral placeholder otherwise. */
function exampleNamespace(patterns: string[]): string {
  const prefix = patterns.find(p => /^[A-Za-z0-9._/-]+\/\*$/.test(p) && !p.startsWith('pkg/'))
  return prefix ? prefix.slice(0, -2) : 'my-team'
}

/** The commands that get an image in or out of this registry, with this
 *  registry's real address filled in. Shown on the overview and wherever a
 *  list is empty — the first thing a newcomer needs is how to push. */
export default function PushGuide({ repo, className }: { repo?: string; className?: string }) {
  const { t } = useTranslation()
  const session = useSession()
  const [direction, setDirection] = useState<Direction>(session.canPush ? 'push' : 'pull')
  const host = registryHost()
  const image = `${host}/${repo ?? `${exampleNamespace(session.repoPatterns)}/my-image`}`

  const steps: [key: string, command: string][] = [
    ['login', `docker login ${host}`],
    ...(direction === 'push'
      ? ([
          ['tag', `docker tag my-image:latest ${image}:1.0.0`],
          ['push', `docker push ${image}:1.0.0`],
        ] as [string, string][])
      : ([
          ['pull', `docker pull ${image}:1.0.0`],
          ['run', `docker run --rm ${image}:1.0.0`],
        ] as [string, string][])),
  ]

  return (
    <div className={cn('space-y-4', className)}>
      {session.canPush && (
        <Segmented
          label={t('pushGuide.direction')}
          value={direction}
          onChange={setDirection}
          options={(['push', 'pull'] as const).map(value => ({ value, label: t(`pushGuide.direction_${value}`) }))}
        />
      )}
      <ol className="space-y-3">
        {steps.map(([key, command], index) => (
          <li key={key} className="space-y-1.5">
            <p className="text-xs font-medium text-muted-foreground">
              {index + 1}. {t(`pushGuide.${key}`)}
            </p>
            <Command>{command}</Command>
          </li>
        ))}
      </ol>

      {registryIsInsecure() && (
        <div className="flex gap-2.5 rounded-lg border border-warning/35 bg-warning/10 px-3 py-2.5 text-xs">
          <TriangleAlert className="mt-px size-3.5 shrink-0 text-warning" />
          <p className="text-pretty">
            {t('pushGuide.insecurePrefix')} <code className="font-medium">{`"insecure-registries": ["${host}"]`}</code>{' '}
            {t('pushGuide.insecureSuffix')}
          </p>
        </div>
      )}
    </div>
  )
}
