import { useTranslation } from 'react-i18next'
import { Page, PageColumns, PageHeader } from '@/components/kit'
import ScansSection from '@/components/ScansSection'
import SigningPoliciesSection from '@/components/SigningPoliciesSection'
import TagRulesSection from '@/components/TagRulesSection'
import VulnerabilityPolicySection from '@/components/VulnerabilityPolicySection'

export default function SecurityPage() {
  const { t } = useTranslation()
  return (
    <Page>
      <PageHeader title={t('security.title')} description={t('security.description')} />
      {/* Two policies side by side on large screens: a toggle stays near its label. */}
      <PageColumns>
        <VulnerabilityPolicySection />
        <SigningPoliciesSection />
      </PageColumns>
      <TagRulesSection />
      <ScansSection />
    </Page>
  )
}
