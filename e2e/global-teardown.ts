import { teardown } from './lib/fixtures.ts'

export default async function globalTeardown(): Promise<void> {
  await teardown()
}
