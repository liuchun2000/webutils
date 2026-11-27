import { useEffect, useRef } from 'react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'

type OutputItem = { id: number; text: string }

export default function SshTerminal({
  sessionId,
  output,
  onInput,
  onCommand,
  onReady,
  onResize,
  onError,
  interactive = true,
  localEcho = false,
}: {
  sessionId: string
  output: OutputItem[]
  onInput: (data: string) => Promise<void>
  onCommand?: (command: string) => void
  onReady?: (cols: number, rows: number) => Promise<void>
  onResize: (cols: number, rows: number) => Promise<void>
  onError: (error: unknown) => void
  interactive?: boolean
  localEcho?: boolean
}) {
  const hostRef = useRef<HTMLDivElement>(null)
  const terminalRef = useRef<Terminal | null>(null)
  const fitRef = useRef<FitAddon | null>(null)
  const lastOutputId = useRef(0)
  const queueRef = useRef<Promise<void>>(Promise.resolve())
  const callbacksRef = useRef({ onInput, onCommand, onReady, onResize, onError })
  const promptRef = useRef<string | null>(null)
  const localEchoRef = useRef(localEcho)
  callbacksRef.current = { onInput, onCommand, onReady, onResize, onError }
  localEchoRef.current = localEcho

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
      if (localEchoRef.current) echoInput(terminal, data)
      enqueue(() => callbacksRef.current.onInput(data))
    })
    const resizeSubscription = terminal.onResize(({ cols, rows }) => {
      enqueue(() => callbacksRef.current.onResize(cols, rows))
    })

    let frame = 0
    let initialSizeSent = false
    const fitTerminal = () => {
      if (!hostRef.current || hostRef.current.clientWidth === 0 || hostRef.current.clientHeight === 0) return
      fit.fit()
      if (!initialSizeSent) {
        initialSizeSent = true
        enqueue(() => callbacksRef.current.onReady?.(terminal.cols, terminal.rows) ?? Promise.resolve())
      }
    }
    const resizeObserver = new ResizeObserver(() => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(fitTerminal)
    })
    resizeObserver.observe(hostRef.current)
    fitTerminal()
    terminal.focus()

    return () => {
      cancelAnimationFrame(frame)
      resizeObserver.disconnect()
      dataSubscription.dispose()
      resizeSubscription.dispose()
      terminal.dispose()
      terminalRef.current = null
      fitRef.current = null
    }
  }, [sessionId, interactive])

  useEffect(() => {
    const terminal = terminalRef.current
    if (!terminal) return
    for (const item of output) {
      if (item.id <= lastOutputId.current) continue
      terminal.write(item.text)
      lastOutputId.current = item.id
    }
  }, [output])

  return <div ref={hostRef} className="min-h-0 flex-1 overflow-hidden bg-zinc-950 p-2" />
}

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

function echoInput(terminal: Terminal, data: string) {
  if (data === '\r') terminal.write('\r\n')
  else if (data === '\x7f' || data === '\b') terminal.write('\b \b')
  else if (data === '\x03') terminal.write('^C\r\n')
  else terminal.write(data)
}
