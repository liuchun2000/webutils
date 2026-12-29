import { describe, expect, it } from 'vitest'
import { buildPromptSuffixSet, isPromptLine } from './sshPrompt'

const defaults = buildPromptSuffixSet('')

describe('isPromptLine', () => {
  it('accepts common prompts', () => {
    for (const line of [
      'user@host:~$ ',
      'root@host:/# ',
      '[user@host cwd]$',
      '> ',
      '❯ ',
      'user@host » ',
      '➜ ',
      '➜  project $ ',
    ]) {
      expect(isPromptLine(line, defaults)).toBe(true)
    }
  })

  it('rejects empty, indented, or non-prompt lines', () => {
    for (const line of [null, '', '   ', 'cat > file', '  $ ', 'hello', '... ', '(gdb) ', 'Enter password: ']) {
      expect(isPromptLine(line, defaults)).toBe(false)
    }
  })

  it('accepts custom suffix chars added by the user', () => {
    const custom = buildPromptSuffixSet(': λ')
    expect(isPromptLine('my-prompt: ', custom)).toBe(true)
    expect(isPromptLine('my-prompt λ ', custom)).toBe(true)
    expect(isPromptLine('my-prompt: ', defaults)).toBe(false)
  })
})
