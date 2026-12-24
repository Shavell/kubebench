import { screen } from '@testing-library/react'
import { expect, it } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { renderWithApp } from '@/test/render'
import { ActivityBar } from './ActivityBar'

it('reports which views are shown as pressed buttons', async () => {
  const { user } = renderWithApp(<ActivityBar />)
  const panel = screen.getByRole('button', { name: 'Toggle Panel' })
  expect(panel.getAttribute('aria-pressed')).toBe('true')
  await user.click(panel)
  expect(useLayoutStore.getState().panelVisible).toBe(false)
  expect(panel.getAttribute('aria-pressed')).toBe('false')
})
