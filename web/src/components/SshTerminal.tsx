import { forwardRef, useEffect, useImperativeHandle, useRef } from 'react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { buildPromptSuffixSet, isPromptLine } from '../lib/sshPrompt'
import '@xterm/xterm/css/xterm.css'

type OutputItem = { id: number; text: string }

export interface SshTerminalHandle {
  hasPendingInput: () => boolean
  runCommand: (command: string) => Promise<void>
}

const SshTerminal = forwardRef<SshTerminalHandle, {
  sessionId: string
  output?: OutputItem[]
  /** 输出直通车：提供时输出不经 React state，直接写入终端（SSH 等高频 TUI 场景） */
  subscribe?: (fn: (text: string) => void) => () => void
  onInput: (data: string) => Promise<void>
  onCommand?: (command: string) => void
  onReady?: (cols: number, rows: number) => Promise<void>
  onResize: (cols: number, rows: number) => Promise<void>
  onError: (error: unknown) => void
  interactive?: boolean
  localEcho?: boolean
  /** 追加的提示符结尾字符（除预置的常见提示符结尾字符外） */
  customPromptSuffixes?: string
}>(function SshTerminal({
  sessionId,
  output,
  subscribe,
  onInput,
  onCommand,
  onReady,
  onResize,
  onError,
  interactive = true,
  localEcho = false,
  customPromptSuffixes = '',
}, ref) {
  const hostRef = useRef<HTMLDivElement>(null)
  const terminalRef = useRef<Terminal | null>(null)
  const fitRef = useRef<FitAddon | null>(null)
  const lastOutputId = useRef(0)
  const queueRef = useRef<Promise<void>>(Promise.resolve())
  const callbacksRef = useRef({ onInput, onCommand, onReady, onResize, onError })
  const promptRef = useRef<string | null>(null)
  // 捕获提示符时光标所在的绝对行号（buffer 坐标，含滚动区），用于在回车时汇总
  // 从提示符行到光标行的全部内容（含粘贴带换行导致屏幕上出现的续行）。
  const promptRowRef = useRef<number | null>(null)
  const localEchoRef = useRef(localEcho)
  const promptSuffixesRef = useRef(buildPromptSuffixSet(customPromptSuffixes))
  const safeWriteRef = useRef<(text: string) => void>(() => {})
  callbacksRef.current = { onInput, onCommand, onReady, onResize, onError }
  localEchoRef.current = localEcho
  promptSuffixesRef.current = buildPromptSuffixSet(customPromptSuffixes)

  // promptRef 只是「提示符快照」，不能单独当作“有未提交输入”的判据：
  // 用户把输入删回空行（如敲了空格再退格）后快照仍然存在，会一直拦住历史命令运行。
  // 因此以屏幕当前行为准：只有当命令行回到提示符（或仅剩空白）时，才清除过期快照并放行；
  // 若屏幕上仍有真实输入，或是 readCommandLine 无法匹配（可能正在运行程序/提示符已变），
  // 则保守地视为占用中。也不能在运行历史命令时无条件清空快照——
  // 那样会把历史命令拼接到用户尚未提交的输入后面。
  const checkPendingInput = () => {
    const terminal = terminalRef.current
    // 备用缓冲区中正在运行全屏程序，输入会被程序接收而非 shell，视为占用中。
    if (terminal?.buffer.active.type === 'alternate') return true
    if (promptRef.current === null) return false
    const text = terminal ? readCommandLine(terminal, promptRef.current, promptRowRef.current) : null
    if (text !== null && text.trim() === '') {
      promptRef.current = null
      promptRowRef.current = null
      return false
    }
    return true
  }

  // 历史命令运行复用与键盘输入相同的串行队列。这里不记录命令：
  // 当前 PTY 会像普通键盘输入一样回显，若确实需要记录，可由现有屏幕读取逻辑处理。
  useImperativeHandle(ref, () => ({
    hasPendingInput() {
      return checkPendingInput()
    },
    runCommand(command: string) {
      const value = command.trim()
      if (!value) return Promise.resolve()
      if (checkPendingInput()) {
        return Promise.reject(new Error('terminal has pending input or a running program; clear it before running a history command'))
      }
      const task = queueRef.current.then(() => callbacksRef.current.onInput(`${value}\r`))
      queueRef.current = task.catch((error: unknown) => {
        callbacksRef.current.onError(error)
      })
      return task
    },
  }), [])

  useEffect(() => {
    if (!hostRef.current) return
    // 会话重建（连接/重连/断开）时清空上一会话遗留的行状态，避免误判为“有未提交输入”。
    promptRef.current = null
    promptRowRef.current = null
    const terminal = new Terminal({
      cursorBlink: true,
      convertEol: false,
      disableStdin: !interactive,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace',
      fontSize: 13,
      scrollback: 5000,
      theme: { background: '#09090b', foreground: '#f4f4f5', cursor: '#f4f4f5' },
    })
    const fit = new FitAddon()
    terminal.loadAddon(fit)
    terminal.open(hostRef.current)
    terminalRef.current = terminal
    fitRef.current = fit

    // xterm 6 的 write 是异步解析的；解析未完成时调用 resize()（fit.addon 内部）
    // 会触发 WriteBuffer.flushSync() 同步重入解析器，解析器检测到 improper
    // continuation 后永久 FAIL——之后所有写入被拒，终端“变砖”（输入正常、
    // 屏幕永不刷新）。因此所有写入统一走 safeWrite 计数，fit/resize 必须
    // 等写入队列清空后再执行；期间到达的 fit 请求只保留最后一次。
    let pendingWrites = 0
    let parkedFit: (() => void) | null = null
    const safeWrite = (text: string) => {
      pendingWrites++
      terminal.write(text, () => {
        pendingWrites--
        if (pendingWrites === 0 && parkedFit) {
          const run = parkedFit
          parkedFit = null
          run()
        }
      })
    }
    const gateFit = (fn: () => void) => {
      if (pendingWrites > 0) parkedFit = fn // latest-wins：布局抖动只需最后一次
      else fn()
    }

    const enqueue = (send: () => Promise<void>) => {
      queueRef.current = queueRef.current.then(send).catch((error: unknown) => {
        callbacksRef.current.onError(error)
      })
    }
    const dataSubscription = terminal.onData((data) => {
      // 粘贴在 bracketed paste 模式下会被包成 \x1b[200~...\x1b[201~。
      // 状态机只看剥离包装后的内容；粘贴点之前的已输入前缀必须保留在 promptRef 中，
      // 否则下一次按键会把"提示符 + 已输入内容"误记成提示符，导致历史命令被截断。
      // 发给服务端的仍是原始 data（保留包装，shell 需要它来区分粘贴）。
      const bracketed = data.includes('\x1b[200~') || data.includes('\x1b[201~')
      const content = data.replaceAll('\x1b[200~', '').replaceAll('\x1b[201~', '')
      // xterm 会自动应答远端发来的终端查询（DA/DSR/光标位置/窗口尺寸/焦点上报等），
      // 这些应答也走 onData，但不是用户输入：连接后 shell 初始化提示符时会立即触发，
      // 若参与状态机就会把空提示符行快照成 promptRef，导致历史命令一直被判定为“有未提交输入”。
      // 应答仍需发给服务端（远端在等它），只是不参与提示符/输入状态判断与本地回显。
      const report = isTerminalReport(content)
      // 全屏程序（vim/nano/less/top 等）会切到备用缓冲区，屏幕上是程序界面而非 shell
      // 命令行：此时不能把屏幕行快照成提示符，也不能把回车当成命令提交，否则编辑器里
      // 显示的文件内容会被整段记为历史命令。同时清掉可能残留的普通缓冲区快照，
      // 避免退出程序后把旧快照和后续输入拼在一起。
      if (terminal.buffer.active.type === 'alternate') {
        promptRef.current = null
        promptRowRef.current = null
      } else if (data === '\r') {
        const command = readCommandLine(terminal, promptRef.current, promptRowRef.current)
        if (command !== null) callbacksRef.current.onCommand?.(command)
        promptRef.current = null
        promptRowRef.current = null
      } else if (!report) {
        // 剪贴板整行复制常带末尾换行，xterm 会把它规整成 \r 并保留在粘贴内容里。
        // bracketed paste 中的换行只是把内容插入当前命令行，并未提交，不能清空提示符快照。
        if (content === '\x03' || (!bracketed && (content.includes('\r') || content.includes('\n')))) {
          promptRef.current = null
          promptRowRef.current = null
        } else if (content.length > 0 && promptRef.current === null) {
          // 只有形态像提示符的行才建立快照；如 cat/heredoc 里顶格输入的行会被拒绝，
          // 后续回车自然不产生历史命令（首次按键可能在远端起回显前，快照行此时为空）。
          const prompt = readLogicalLine(terminal)
          if (isPromptLine(prompt, promptSuffixesRef.current)) {
            promptRef.current = prompt
            const buffer = terminal.buffer.active
            promptRowRef.current = buffer.baseY + buffer.cursorY
          }
        }
      }
      if (localEchoRef.current && !report) echoInput(safeWrite, content)
      enqueue(() => callbacksRef.current.onInput(data))
    })
    const resizeSubscription = terminal.onResize(({ cols, rows }) => {
      enqueue(() => callbacksRef.current.onResize(cols, rows))
    })

    let frame = 0
    let initialSizeSent = false
    const fitTerminal = () => {
      if (!hostRef.current || hostRef.current.clientWidth === 0 || hostRef.current.clientHeight === 0) return
      gateFit(() => {
        fit.fit()
        if (!initialSizeSent) {
          initialSizeSent = true
          enqueue(() => callbacksRef.current.onReady?.(terminal.cols, terminal.rows) ?? Promise.resolve())
        }
      })
    }
    const resizeObserver = new ResizeObserver(() => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(fitTerminal)
    })
    resizeObserver.observe(hostRef.current)
    fitTerminal()
    terminal.focus()

    // 直通车输出：后端事件直接写入终端，绕过 React state
    let unsubOutput: (() => void) | null = null
    if (subscribe) unsubOutput = subscribe(safeWrite)
    safeWriteRef.current = safeWrite

    return () => {
      unsubOutput?.()
      parkedFit = null
      resizeObserver.disconnect()
      dataSubscription.dispose()
      resizeSubscription.dispose()
      terminal.dispose()
      terminalRef.current = null
      fitRef.current = null
    }
  }, [sessionId, interactive, subscribe])

  useEffect(() => {
    if (!output) return
    const write = safeWriteRef.current
    for (const item of output) {
      if (item.id <= lastOutputId.current) continue
      write(item.text)
      lastOutputId.current = item.id
    }
  }, [output])

  return <div ref={hostRef} className="min-h-0 flex-1 overflow-hidden bg-zinc-950 p-2" />
})

export default SshTerminal

function readLogicalLine(terminal: Terminal): string | null {
  const buffer = terminal.buffer.active
  const end = buffer.baseY + buffer.cursorY
  if (end < 0 || end >= buffer.length || !buffer.getLine(end)) return null
  let start = end
  while (start > 0 && buffer.getLine(start)?.isWrapped) start--
  const lines: string[] = []
  for (let row = start; row <= end; row++) {
    const line = buffer.getLine(row)
    if (!line) return null
    lines.push(line.translateToString(true))
  }
  return lines.join('')
}

// 判断 onData 内容是否为 xterm 自动生成的终端查询应答（非用户键盘输入）。
// 覆盖：DA1/DA2（…c）、DSR 状态（…n）、光标位置（…R）、窗口尺寸（…t）、
// DECRPM（…$y）、键盘协议（…u）、焦点上报（\x1b[I / \x1b[O）、OSC/DCS 应答。
function isTerminalReport(data: string): boolean {
  if (data === '\x1b[I' || data === '\x1b[O') return true
  if (/^\x1b\[[?>]?[\d;]*\$?[cntRyu]$/.test(data)) return true
  if (/^\x1b[\]P]/.test(data)) return true
  return false
}

// 回车时按“提示符行 → 光标行”汇总整条命令：
// - 自动换行（isWrapped）与粘贴内容里的换行都会让命令跨多行显示，
//   因此按行号区间拼接，避免只读光标所在逻辑行丢失前缀。
// - 首段需以捕获的提示符开头，截掉提示符后即命令；硬换行行直接拼接，保持原输入文本。
function readCommandLine(terminal: Terminal, prompt: string | null, promptRow: number | null): string | null {
  if (prompt === null || promptRow === null) return null
  const buffer = terminal.buffer.active
  const end = buffer.baseY + buffer.cursorY
  if (end < promptRow || end >= buffer.length) return null
  let start = promptRow
  while (start > 0 && buffer.getLine(start)?.isWrapped) start--
  const lines: string[] = []
  for (let row = start; row <= end; row++) {
    const line = buffer.getLine(row)
    if (!line) return null
    lines.push(line.translateToString(true))
  }
  const full = lines.join('')
  if (!full.startsWith(prompt)) return null
  return full.slice(prompt.length)
}

function echoInput(write: (text: string) => void, data: string) {
  if (data === '\r') write('\r\n')
  else if (data === '\x7f' || data === '\b') write('\b \b')
  else if (data === '\x03') write('^C\r\n')
  else write(data)
}
