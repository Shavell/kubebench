/**
 * What to do when an apply finishes, from the text that was sent and the
 * tab's session as it is now (undefined: the tab was closed meanwhile):
 * - ignore: the tab is gone, leave it alone;
 * - failed: show the outcome and unlock, keeping the draft;
 * - close: the applied text is still the draft, leave the editor;
 * - keep: the draft changed after it was sent, keep it as an unsaved draft
 *   against the object's new live version.
 * Every action but ignore also clears the session's apply lock.
 */
export type ApplyFinish = 'ignore' | 'failed' | 'close' | 'keep'

export function afterApply(sent: string, current: { draft: string } | undefined, failed: boolean): ApplyFinish {
  if (!current) return 'ignore'
  if (failed) return 'failed'
  return current.draft === sent ? 'close' : 'keep'
}
