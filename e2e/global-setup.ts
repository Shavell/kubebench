import { setup } from './lib/fixtures.ts'

export default async function globalSetup(): Promise<void> {
  await setup()
}
