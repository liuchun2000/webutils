import { forwardRef, useEffect, useImperativeHandle, useRef } from 'react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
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
}, ref) {
  const hostRef = useRef<HTMLDivElement>(null)
  const terminalRef = useRef<Terminal | null>(null)
  const fitRef = useRef<FitAddon | null>(null)
  const lastOutputId = useRef(0)
  const queueRef = useRef<Promise<void>>(Promise.resolve())
  const callbacksRef = useRef({ onInput, onCommand, onReady, onResize, onError })
  const promptRef = useRef<string | null>(null)
  const localEchoRef = useRef(localEcho)
  const safeWriteRef = useRef<(text: string) => void>(() => {})
  callbacksRef.current = { onInput, onCommand, onReady, onResize, onError }
  localEchoRef.current = localEcho

  // 历史命令运行复用与键盘输入相同的串行队列。这里不记录命令：
  // 当前 PTY 会像普通键盘输入一样回显，若确实需要记录，可由现有屏幕读取逻辑处理。
  useImperativeHandle(ref, () => ({
    hasPendingInput() {
      return promptRef.current !== null
    },
    runCommand(command: string) {
      const value = command.trim()
      if (!value) return Promise.resolve()
      if (promptRef.current !== null) {
        return Promise.reject(new Error('终端当前有未提交输入或正在运行程序，请先清空后再运行历史命令'))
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
      if (data === '\r') {
        const screenLine = readLogicalLine(terminal)
        const prompt = promptRef.current
        if (screenLine !== null && prompt !== null && screenLine.startsWith(prompt)) {
          callbacksRef.current.onCommand?.(screenLine.slice(prompt.length))
        }
        promptRef.current = null
      } else if (data === '\x03' || data.includes('\x1b[200~') || data.includes('\x1b[201~') || data.includes('\r') || data.includes('\n')) {
        promptRef.current = null
      } else if (promptRef.current === null) {
        promptRef.current = readLogicalLine(terminal)
      }
      if (localEchoRef.current) echoInput(safeWrite, data)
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
  let end = buffer.baseY + buffer.cursorY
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

function echoInput(write: (text: string) => void, data: string) {
  if (data === '\r') write('\r\n')
  else if (data === '\x7f' || data === '\b') write('\b \b')
  else if (data === '\x03') write('^C\r\n')
  else write(data)
}
