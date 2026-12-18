import { cleanup } from '@testing-library/react'
import { afterEach, beforeEach, vi } from 'vitest'
import { resetTestEnvironment } from './render'

// Monaco needs a real browser; component tests use a plain textarea instead.
vi.mock('@/shared/editor/CodeEditor', async () => (await import('./editorStubs')).codeEditorModule)
vi.mock('@/shared/editor/DiffEditor', async () => (await import('./editorStubs')).diffEditorModule)

beforeEach(() => resetTestEnvironment())
afterEach(() => cleanup())
