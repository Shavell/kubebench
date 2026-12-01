import { useTranslation } from 'react-i18next'
import { refreshData } from '@/data/DataContext'
import { Button } from '@/shared/Button'
import { NS } from '../i18n'

export function ReloadButton() {
  const { t } = useTranslation(NS)
  return (
    <Button variant="secondary" icon="refresh" onClick={refreshData}>
      {t('actions.reload')}
    </Button>
  )
}
