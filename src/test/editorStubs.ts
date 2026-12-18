import { createElement } from 'react'
import type { CodeEditorProps, DiffEditorProps } from '@/shared/editor/types'

/** Stand-in for the Monaco code editor: a textarea with the same props. */
const CodeEditor = ({ value, onChange, readOnly, ariaLabel }: CodeEditorProps) =>
  createElement('textarea', {
    'aria-label': ariaLabel,
    value,
    readOnly: readOnly || !onChange,
    onChange: (e: { target: { value: string } }) => onChange?.(e.target.value),
  })

/** Stand-in for the Monaco diff editor: the modified side as a textarea. */
const DiffEditor = ({ modified, onChange, readOnly = true }: DiffEditorProps) =>
  createElement('textarea', {
    'aria-label': 'modified',
    value: modified,
    readOnly,
    onChange: (e: { target: { value: string } }) => onChange?.(e.target.value),
  })

export const codeEditorModule = { CodeEditor }
export const diffEditorModule = { DiffEditor }
