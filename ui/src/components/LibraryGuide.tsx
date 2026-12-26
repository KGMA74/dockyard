import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { exampleNames, guideSteps, type Direction, type Tool } from '@/lib/libraries'
import { usePackages } from '@/lib/queries'
import { Link } from '@/lib/router'
import { useSession } from '@/lib/session'
import { CodeBlock, Segmented } from './kit'

const TOOLS: Tool[] = ['gradle', 'maven', 'npm', 'pypi', 'cargo', 'composer', 'go', 'actions']

/** How to publish and install libraries with each build tool, as files to
 *  paste with this server's address and the team's own names filled in. */
export default function LibraryGuide() {
  const { t } = useTranslation()
  const session = useSession()
  const libraries = usePackages()
  const [tool, setTool] = useState<Tool>('gradle')
  const [direction, setDirection] = useState<Direction>(session.canPush ? 'publish' : 'install')

  const names = (libraries.data?.packages ?? []).map(library => library.name)
  const steps = guideSteps(tool, direction, {
    url: libraries.data?.public_url || window.location.origin,
    cached: libraries.data?.cached,
    ...exampleNames(names, session.repoPatterns),
  })

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-2">
        <Segmented
          label={t('guide.direction')}
          value={direction}
          onChange={setDirection}
          options={[
            ...(session.canPush ? [{ value: 'publish' as const, label: t('guide.publish') }] : []),
            { value: 'install', label: t('guide.install') },
          ]}
        />
        <Segmented
          label={t('guide.tool')}
          value={tool}
          onChange={setTool}
          options={TOOLS.map(value => ({ value, label: t(`guide.tools.${value}`) }))}
        />
      </div>

      <ol className="space-y-5">
        {steps.map((step, index) => (
          <li key={`${tool}-${direction}-${step.id}`} className="grid gap-x-3 gap-y-2 sm:grid-cols-[1.5rem_minmax(0,1fr)]">
            <span
              aria-hidden="true"
              className="hidden size-6 items-center justify-center rounded-full border text-xs font-medium tabular-nums sm:flex"
            >
              {index + 1}
            </span>
            <div className="min-w-0 space-y-2">
              <p className="pt-0.5 text-sm text-pretty">
                {t(`guide.steps.${step.id}`)}{' '}
                {(step.id.toLowerCase().endsWith('credentials') || step.id === 'composerAuth' || step.id === 'netrc' || step.id === 'secrets') && session.isAdmin && (
                  <Link to="/access" className="font-medium text-primary underline-offset-4 hover:underline">
                    {t('guide.createRobot')}
                  </Link>
                )}
              </p>
              <CodeBlock file={step.file} shell={step.shell}>
                {step.code}
              </CodeBlock>
            </div>
          </li>
        ))}
      </ol>
      {direction === 'publish' && <p className="max-w-3xl text-xs text-muted-foreground text-pretty">{t('guide.immutable')}</p>}
    </div>
  )
}
