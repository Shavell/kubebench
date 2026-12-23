/** A Kubernetes LabelSelector object (`spec.selector` of the workload kinds). */
export interface LabelSelector {
  matchLabels?: Record<string, string>
  matchExpressions?: { key: string; operator: string; values?: string[] }[]
}

/**
 * A Kubernetes label selector in the string syntax of `labelSelector=`
 * (`app=web,tier in (a,b),!legacy`), or null when it selects nothing.
 */
export function selectorString(selector: LabelSelector | undefined): string | null {
  const parts = Object.entries(selector?.matchLabels ?? {}).map(([key, value]) => `${key}=${value}`)
  for (const { key, operator, values = [] } of selector?.matchExpressions ?? []) {
    switch (operator) {
      case 'In':
        parts.push(`${key} in (${values.join(',')})`)
        break
      case 'NotIn':
        parts.push(`${key} notin (${values.join(',')})`)
        break
      case 'Exists':
        parts.push(key)
        break
      case 'DoesNotExist':
        parts.push(`!${key}`)
        break
    }
  }
  return parts.length ? parts.join(',') : null
}

/**
 * A matcher for a label selector in the Kubernetes string syntax
 * (`a=b`, `a==b`, `a!=b`, `a in (x,y)`, `a notin (x)`, `a`, `!a`), or null
 * when it does not parse or is empty.
 */
export function parseSelector(selector: string): ((labels: Record<string, string>) => boolean) | null {
  const tests: ((labels: Record<string, string>) => boolean)[] = []
  for (const raw of splitRequirements(selector)) {
    const req = raw.trim()
    let m: RegExpExecArray | null
    if ((m = /^([\w./-]+)\s*(==|=|!=)\s*([\w./-]*)$/.exec(req))) {
      const [, key, op, value] = m
      tests.push(op === '!=' ? (l) => l[key] !== value : (l) => l[key] === value)
    } else if ((m = /^([\w./-]+)\s+(in|notin)\s*\(([^)]*)\)$/.exec(req))) {
      const [, key, op, list] = m
      const values = list.split(',').map((v) => v.trim())
      tests.push(op === 'in' ? (l) => values.includes(l[key]) : (l) => !values.includes(l[key]))
    } else if ((m = /^!([\w./-]+)$/.exec(req))) {
      const key = m[1]
      tests.push((l) => !(key in l))
    } else if ((m = /^([\w./-]+)$/.exec(req))) {
      const key = m[1]
      tests.push((l) => key in l)
    } else {
      return null
    }
  }
  return tests.length ? (labels) => tests.every((test) => test(labels)) : null
}

/** Splits at the commas between requirements, not those inside `( … )`. */
function splitRequirements(selector: string): string[] {
  const parts: string[] = []
  let depth = 0
  let start = 0
  for (let i = 0; i < selector.length; i++) {
    if (selector[i] === '(') depth++
    else if (selector[i] === ')') depth--
    else if (selector[i] === ',' && depth === 0) {
      parts.push(selector.slice(start, i))
      start = i + 1
    }
  }
  parts.push(selector.slice(start))
  return parts.filter((p) => p.trim() !== '')
}
