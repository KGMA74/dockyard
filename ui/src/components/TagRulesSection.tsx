import { useState } from 'react'
import { Lock, Plus, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { createTagRule, deleteTagRule, type TagRule } from '@/api'
import { keys, useInvalidate, useTagRules } from '@/lib/queries'
import { ConfirmDialog, EmptyState, Field, FormDialog, isUnavailable, Panel, QueryPanel, RowAction, Section } from './kit'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

function RuleDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const invalidate = useInvalidate()
  const [repos, setRepos] = useState('*')
  const [tags, setTags] = useState('v*')
  return (
    <FormDialog
      title={t('tagRules.new')}
      description={t('tagRules.newIntro')}
      submitLabel={t('tagRules.create')}
      onSubmit={async () => {
        await createTagRule(repos.trim(), tags.trim())
        await invalidate(keys.tagRules)
        onClose()
      }}
      onClose={onClose}
      canSubmit={repos.trim() !== '' && tags.trim() !== ''}
    >
      <Field label={t('fields.repoPattern')} hint={t('fields.repoPatternHint')}>
        {ids => <Input {...ids} value={repos} onChange={e => setRepos(e.target.value)} className="font-mono" spellCheck={false} required />}
      </Field>
      <Field label={t('tagRules.tags')} hint={t('tagRules.tagsHint')}>
        {ids => <Input {...ids} value={tags} onChange={e => setTags(e.target.value)} className="font-mono" spellCheck={false} required />}
      </Field>
    </FormDialog>
  )
}

/** Tags that keep naming the same image for ever once pushed. */
export default function TagRulesSection() {
  const { t } = useTranslation()
  const rules = useTagRules()
  const invalidate = useInvalidate()
  const [creating, setCreating] = useState(false)
  const [deleting, setDeleting] = useState<TagRule | null>(null)

  // Proxy mode: the upstream decides what its tags may do.
  if (rules.isError && isUnavailable(rules.error)) return null

  return (
    <Section
      id="tag-rules"
      title={t('tagRules.title')}
      description={t('tagRules.description')}
      actions={
        <Button variant="outline" size="sm" onClick={() => setCreating(true)}>
          <Plus />
          {t('tagRules.new')}
        </Button>
      }
    >
      <QueryPanel
        query={rules}
        skeletonRows={2}
        isEmpty={data => data.length === 0}
        empty={<EmptyState compact icon={Lock} title={t('tagRules.emptyTitle')} description={t('tagRules.emptyBody')} />}
      >
        {data => (
          <Panel>
            <ul className="divide-y">
              {data.map(rule => (
                <li key={rule.id} className="flex items-center gap-3 px-4 py-2">
                  <Lock className="size-4 shrink-0 text-muted-foreground" />
                  <code className="min-w-0 flex-1 truncate text-xs font-medium">
                    {rule.repo_pattern}:{rule.tag_pattern}
                  </code>
                  <RowAction label={t('tagRules.delete')} onClick={() => setDeleting(rule)} destructive>
                    <Trash2 />
                  </RowAction>
                </li>
              ))}
            </ul>
          </Panel>
        )}
      </QueryPanel>

      {creating && <RuleDialog onClose={() => setCreating(false)} />}
      {deleting && (
        <ConfirmDialog
          title={t('tagRules.delete')}
          description={t('tagRules.deleteBody', { pattern: `${deleting.repo_pattern}:${deleting.tag_pattern}` })}
          confirmLabel={t('common.delete')}
          destructive
          onConfirm={async () => {
            await deleteTagRule(deleting.id)
            setDeleting(null)
            await invalidate(keys.tagRules)
          }}
          onCancel={() => setDeleting(null)}
        />
      )}
    </Section>
  )
}
