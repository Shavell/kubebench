// `node e2e/lib/cli.ts teardown` removes what an interrupted run left behind
// (scripts/e2e.sh calls it when the run state file is still there).
import { setup, teardown } from './fixtures.ts'

const cmd = process.argv[2]
if (cmd === 'setup') await setup()
else if (cmd === 'teardown') await teardown()
else {
  console.error('usage: cli.ts setup|teardown')
  process.exit(2)
}
