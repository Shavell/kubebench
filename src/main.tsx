import { createRoot } from 'react-dom/client'
import '@vscode/codicons/dist/codicon.css'
import '@/core/theme/theme.css'
import '@/i18n'
import '@/core/locales'
// Starts itself: follows the Settings theme and, for "system", the OS.
import '@/core/theme/themeController'
import { startApp } from '@/core/boot/startApp'
import { registry } from '@/core/plugin/registry'
import { adminPlugins, allPlugins } from '@/plugins'

allPlugins.forEach((plugin) => registry.register(plugin))
// Logging only: plugin boundaries and the workbench boundary decide what is shown.
const root = createRoot(document.getElementById('root')!, {
  onCaughtError: (error, info) => console.error('KubeBench: a view failed to render', error, info.componentStack),
  onUncaughtError: (error, info) => console.error('KubeBench: rendering failed', error, info.componentStack),
})
void startApp(root, { adminPlugins })
