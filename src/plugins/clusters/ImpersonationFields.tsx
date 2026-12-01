import { useTranslation } from 'react-i18next'
import { MAX_IMPERSONATION_PREFIX } from '@/data/rules'
import type { ClusterImpersonation } from '@/data/types'
import { Checkbox, Field, TextInput } from '@/shared/form'
import { prefixProblems, type PrefixField } from './impersonation'
import { CLUSTERS_NS } from './namespace'

/**
 * Kubernetes impersonation per user (design §7.17): when on, every request
 * of a user on the cluster is sent as that user, so the cluster's RBAC and
 * audit log see them. The cluster's credential then needs the impersonate
 * permission.
 */
export function ImpersonationFields({
  value,
  onChange,
  disabled,
  showProblems,
}: {
  value: ClusterImpersonation
  onChange: (value: ClusterImpersonation) => void
  disabled?: boolean
  showProblems?: boolean
}) {
  const { t } = useTranslation(CLUSTERS_NS)
  const problems = showProblems ? prefixProblems(value) : {}
  const set = <K extends keyof ClusterImpersonation>(key: K) => (v: ClusterImpersonation[K]) => onChange({ ...value, [key]: v })
  const prefix = (field: PrefixField, placeholder: string) => (
    <Field
      label={t(`impersonation.${field}`)}
      help={t(`impersonation.${field}Help`)}
      error={problems[field] ? t(problems[field], { max: MAX_IMPERSONATION_PREFIX }) : null}
    >
      <TextInput value={value[field]} onChange={set(field)} placeholder={placeholder} monospace disabled={disabled} />
    </Field>
  )
  const example = `${value.userPrefix}alice`
  return (
    <div className="clusters__impersonation">
      <Checkbox
        checked={value.enabled}
        onChange={set('enabled')}
        disabled={disabled}
        label={t('impersonation.enabled')}
        description={t('impersonation.enabledHelp')}
      />
      {value.enabled && (
        <>
          {prefix('userPrefix', 'kubebench:')}
          {prefix('externalUserPrefix', 'oidc:')}
          {prefix('groupPrefix', 'oidc:')}
          <Checkbox
            checked={value.roleGroup}
            onChange={set('roleGroup')}
            disabled={disabled}
            label={t('impersonation.roleGroup')}
            description={t('impersonation.roleGroupHelp')}
          />
          <Checkbox
            checked={value.sourceExtra}
            onChange={set('sourceExtra')}
            disabled={disabled}
            label={t('impersonation.sourceExtra')}
            description={t('impersonation.sourceExtraHelp')}
          />
          <p className="clusters__impersonation-note">
            {t('impersonation.example', { user: example })} {t('impersonation.permission')}
          </p>
        </>
      )}
    </div>
  )
}
