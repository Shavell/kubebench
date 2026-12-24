import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'
import { ResizeHandle } from './ResizeHandle'

it('is a focusable separator that the arrow keys move', async () => {
  const user = userEvent.setup()
  const onResize = vi.fn()
  const { rerender } = render(
    <ResizeHandle orientation="vertical" label="Resize sidebar" value={260} min={170} max={520} onResize={onResize} />,
  )
  const handle = screen.getByRole('separator', { name: 'Resize sidebar' })
  expect(handle.getAttribute('aria-orientation')).toBe('vertical')
  expect(handle.getAttribute('aria-valuenow')).toBe('260')
  expect(handle.getAttribute('aria-valuemin')).toBe('170')
  expect(handle.getAttribute('aria-valuemax')).toBe('520')
  await user.tab()
  expect(document.activeElement).toBe(handle)
  // The same deltas a drag to the right or left would report.
  await user.keyboard('{ArrowRight}{ArrowLeft}{ArrowDown}')
  expect(onResize.mock.calls).toEqual([[10], [-10]])

  onResize.mockClear()
  rerender(<ResizeHandle orientation="horizontal" label="Resize panel" value={200} min={90} max={600} onResize={onResize} />)
  expect(screen.getByRole('separator', { name: 'Resize panel' }).getAttribute('aria-orientation')).toBe('horizontal')
  await user.keyboard('{ArrowDown}{ArrowUp}{ArrowRight}')
  expect(onResize.mock.calls).toEqual([[10], [-10]])
})
