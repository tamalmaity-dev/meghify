import { useCallback, useEffect, useRef, useState } from "react";
import type { ITheme } from "@xterm/xterm";
import {
  Check,
  Copy,
  Eraser,
  Maximize2,
  Minimize2,
  Minus,
  Plus,
  RotateCw,
  Terminal as TerminalIcon,
  WifiOff,
} from "lucide-react";
import { toast } from "sonner";
import { cn } from "@/lib/utils";
import { useTheme } from "@/lib/theme";

const PREFS_KEY = "meghify.terminal.prefs";
const MIN_FONT = 10;
const MAX_FONT = 22;

type TerminalPrefs = { theme: string; fontSize: number };

const THEMES: Record<string, { label: string; light?: boolean; theme: ITheme }> = {
  midnight: {
    label: "Midnight",
    theme: {
      background: "#0c0c12",
      foreground: "#e8e8f0",
      cursor: "#a78bfa",
      cursorAccent: "#0c0c12",
      selectionBackground: "#4c3b7a80",
      black: "#181822",
      red: "#f07178",
      green: "#7fd88f",
      yellow: "#ffcb6b",
      blue: "#82aaff",
      magenta: "#c792ea",
      cyan: "#89ddff",
      white: "#d6d6df",
      brightBlack: "#636374",
      brightRed: "#ff8b92",
      brightGreen: "#a5e8b0",
      brightYellow: "#ffe08a",
      brightBlue: "#a6c1ff",
      brightMagenta: "#ddb6ff",
      brightCyan: "#b4eaff",
      brightWhite: "#ffffff",
    },
  },
  graphite: {
    label: "Graphite",
    theme: {
      background: "#16161a",
      foreground: "#e4e4e7",
      cursor: "#a1a1aa",
      cursorAccent: "#16161a",
      selectionBackground: "#3f3f46aa",
      black: "#27272a",
      red: "#fca5a5",
      green: "#86efac",
      yellow: "#fde68a",
      blue: "#93c5fd",
      magenta: "#d8b4fe",
      cyan: "#a5f3fc",
      white: "#e4e4e7",
      brightBlack: "#71717a",
      brightRed: "#fecaca",
      brightGreen: "#bbf7d0",
      brightYellow: "#fef3c7",
      brightBlue: "#bfdbfe",
      brightMagenta: "#e9d5ff",
      brightCyan: "#cffafe",
      brightWhite: "#fafafa",
    },
  },
  solarized: {
    label: "Solarized",
    theme: {
      background: "#002b36",
      foreground: "#93a1a1",
      cursor: "#b58900",
      cursorAccent: "#002b36",
      selectionBackground: "#073642cc",
      black: "#073642",
      red: "#dc322f",
      green: "#859900",
      yellow: "#b58900",
      blue: "#268bd2",
      magenta: "#d33682",
      cyan: "#2aa198",
      white: "#eee8d5",
      brightBlack: "#586e75",
      brightRed: "#cb4b16",
      brightGreen: "#93a1a1",
      brightYellow: "#fdf6e3",
      brightBlue: "#839496",
      brightMagenta: "#6c71c4",
      brightCyan: "#93a1a1",
      brightWhite: "#fdf6e3",
    },
  },
  dracula: {
    label: "Dracula",
    theme: {
      background: "#282a36",
      foreground: "#f8f8f2",
      cursor: "#ff79c6",
      cursorAccent: "#282a36",
      selectionBackground: "#44475acc",
      black: "#21222c",
      red: "#ff5555",
      green: "#50fa7b",
      yellow: "#f1fa8c",
      blue: "#bd93f9",
      magenta: "#ff79c6",
      cyan: "#8be9fd",
      white: "#f8f8f2",
      brightBlack: "#6272a4",
      brightRed: "#ff6e6e",
      brightGreen: "#69ff94",
      brightYellow: "#ffffa5",
      brightBlue: "#d6acff",
      brightMagenta: "#ff92df",
      brightCyan: "#a4ffff",
      brightWhite: "#ffffff",
    },
  },
  paper: {
    label: "Paper (Light)",
    light: true,
    theme: {
      background: "#f7f4ed",
      foreground: "#3f3a33",
      cursor: "#7c5cbf",
      cursorAccent: "#f7f4ed",
      selectionBackground: "#d9d0f0cc",
      black: "#3f3a33",
      red: "#b33939",
      green: "#307b52",
      yellow: "#946b00",
      blue: "#3566a8",
      magenta: "#8b4a8f",
      cyan: "#1f7a7a",
      white: "#e7e1d6",
      brightBlack: "#7a746a",
      brightRed: "#cf5b5b",
      brightGreen: "#4a9b6d",
      brightYellow: "#b38a24",
      brightBlue: "#5385c6",
      brightMagenta: "#a96bad",
      brightCyan: "#3c9999",
      brightWhite: "#ffffff",
    },
  },
};

function loadPrefs(defaultTheme: string): TerminalPrefs {
  const fallback: TerminalPrefs = { theme: defaultTheme, fontSize: 13 };
  try {
    const raw = localStorage.getItem(PREFS_KEY);
    if (!raw) return fallback;
    const parsed = JSON.parse(raw) as Partial<TerminalPrefs>;
    return {
      theme: parsed.theme && THEMES[parsed.theme] ? parsed.theme : fallback.theme,
      fontSize:
        typeof parsed.fontSize === "number"
          ? Math.min(MAX_FONT, Math.max(MIN_FONT, parsed.fontSize))
          : fallback.fontSize,
    };
  } catch {
    return fallback;
  }
}

type ConnectionState = "connecting" | "connected" | "reconnecting" | "disconnected";

const STATUS_TEXT: Record<ConnectionState, string> = {
  connecting: "Connecting",
  connected: "Connected",
  reconnecting: "Reconnecting",
  disconnected: "Disconnected",
};

const STATUS_DOT: Record<ConnectionState, string> = {
  connecting: "bg-faint animate-pulse",
  connected: "bg-ok",
  reconnecting: "bg-warn animate-pulse",
  disconnected: "bg-danger",
};

const STATUS_PILL_DARK: Record<ConnectionState, string> = {
  connecting: "border-white/10 bg-white/5 text-white/60",
  connected: "border-emerald-500/25 bg-emerald-500/10 text-emerald-300",
  reconnecting: "border-amber-500/25 bg-amber-500/10 text-amber-300",
  disconnected: "border-rose-500/25 bg-rose-500/10 text-rose-300",
};

const STATUS_PILL_LIGHT: Record<ConnectionState, string> = {
  connecting: "border-black/10 bg-black/5 text-stone-600",
  connected: "border-emerald-600/25 bg-emerald-600/10 text-emerald-800",
  reconnecting: "border-amber-600/25 bg-amber-600/10 text-amber-800",
  disconnected: "border-rose-600/25 bg-rose-600/10 text-rose-800",
};

export function XTerminal({
  url,
  banner,
  title,
  subtitle,
  className,
  toolbar = true,
}: {
  url: string;
  banner?: string;
  title?: string;
  subtitle?: string;
  className?: string;
  toolbar?: boolean;
}) {
  const { resolvedTheme } = useTheme();
  const host = useRef<HTMLDivElement>(null);
  const termRef = useRef<{
    term: import("@xterm/xterm").Terminal;
    fit: import("@xterm/addon-fit").FitAddon;
  } | null>(null);
  const connectRef = useRef<(() => void) | null>(null);
  const prefsRef = useRef<TerminalPrefs | null>(null);
  const [prefs, setPrefs] = useState<TerminalPrefs>(() =>
    loadPrefs(resolvedTheme === "light" ? "paper" : "midnight"),
  );
  const [status, setStatus] = useState<ConnectionState>("connecting");
  const [fullscreen, setFullscreen] = useState(false);
  const [copied, setCopied] = useState(false);
  const theme = THEMES[prefs.theme] ?? THEMES.midnight;
  const lightToolbar = Boolean(theme.light);

  useEffect(() => {
    prefsRef.current = prefs;
    try {
      localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
    } catch {
      // Private-mode storage quotas must not break the terminal.
    }
  }, [prefs]);

  useEffect(() => {
    if (!fullscreen) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") setFullscreen(false);
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [fullscreen]);

  useEffect(() => {
    const live = termRef.current;
    if (!live) return;
    const id = requestAnimationFrame(() => {
      live.fit.fit();
      live.term.focus();
    });
    return () => cancelAnimationFrame(id);
  }, [fullscreen]);

  useEffect(() => {
    const hostEl = host.current;
    if (!hostEl) return;
    let disposed = false;
    let socket: WebSocket | undefined;
    let retryTimer: number | undefined;
    let stableTimer: number | undefined;
    let retries = 0;
    let intentionalClose = false;
    let removeResizeListener: (() => void) | undefined;
    let resizeObserver: ResizeObserver | undefined;
    let termInstance: import("@xterm/xterm").Terminal | undefined;

    (async () => {
      const [{ Terminal }, { FitAddon }] = await Promise.all([
        import("@xterm/xterm"),
        import("@xterm/addon-fit"),
      ]);
      if (disposed || !hostEl) return;

      const initialPrefs = prefsRef.current ?? { theme: "midnight", fontSize: 13 };
      const initialTheme = THEMES[initialPrefs.theme] ?? THEMES.midnight;
      const term = new Terminal({
        cursorBlink: true,
        cursorStyle: "block",
        fontSize: initialPrefs.fontSize,
        lineHeight: 1.38,
        fontFamily: '"JetBrains Mono", ui-monospace, "Cascadia Code", Menlo, monospace',
        theme: initialTheme.theme,
        scrollback: 5000,
        allowProposedApi: true,
      });
      termInstance = term;
      const fit = new FitAddon();
      term.loadAddon(fit);
      term.open(hostEl);
      fit.fit();
      termRef.current = { term, fit };

      const sendResize = () => {
        if (socket?.readyState === WebSocket.OPEN) {
          socket.send(JSON.stringify({ type: "resize", rows: term.rows, cols: term.cols }));
        }
      };

      const refit = () => {
        if (disposed || !hostEl.clientWidth || !hostEl.clientHeight) return;
        try {
          fit.fit();
          sendResize();
        } catch {
          // Ignore transient fit calls during teardown.
        }
      };

      const scheduleReconnect = () => {
        if (disposed || intentionalClose) return;
        if (retries >= 5) {
          setStatus("disconnected");
          term.writeln("\r\n\x1b[31mConnection lost.\x1b[0m Use Reconnect in the toolbar above.");
          return;
        }
        retries += 1;
        setStatus("reconnecting");
        const delay = Math.min(1000 * 2 ** (retries - 1), 15000);
        term.writeln(
          `\r\n\x1b[33mConnection lost. Reconnecting in ${Math.round(delay / 1000)}s…\x1b[0m`,
        );
        retryTimer = window.setTimeout(connect, delay);
      };

      const connect = () => {
        if (disposed) return;
        window.clearTimeout(retryTimer);
        window.clearTimeout(stableTimer);
        if (socket) {
          socket.onclose = null;
          socket.close();
        }
        setStatus(retries > 0 ? "reconnecting" : "connecting");
        const ws = new WebSocket(url);
        socket = ws;
        ws.binaryType = "arraybuffer";

        ws.addEventListener("open", () => {
          if (disposed || socket !== ws) return;
          const reconnected = retries > 0;
          setStatus("connected");
          term.writeln(
            reconnected
              ? "\r\n\x1b[32mReconnected.\x1b[0m\r\n"
              : (banner ?? "\r\nConnected.\r\n"),
          );
          window.clearTimeout(stableTimer);
          stableTimer = window.setTimeout(() => {
            retries = 0;
          }, 5000);
          requestAnimationFrame(() => {
            refit();
            term.focus();
          });
        });
        ws.addEventListener("message", (event) => {
          if (disposed) return;
          if (event.data instanceof ArrayBuffer) {
            term.write(new Uint8Array(event.data));
            return;
          }
          term.writeln(String(event.data));
        });
        ws.addEventListener("close", () => {
          if (socket !== ws) return;
          window.clearTimeout(stableTimer);
          scheduleReconnect();
        });
      };

      connectRef.current = () => {
        if (disposed) return;
        retries = 0;
        connect();
      };

      term.onData((data) => {
        if (socket?.readyState === WebSocket.OPEN) socket.send(data);
      });
      term.onResize(() => sendResize());

      if (typeof ResizeObserver !== "undefined") {
        resizeObserver = new ResizeObserver(() => {
          requestAnimationFrame(refit);
        });
        resizeObserver.observe(hostEl);
      }

      window.addEventListener("resize", refit);
      removeResizeListener = () => window.removeEventListener("resize", refit);

      connect();
    })();

    return () => {
      disposed = true;
      intentionalClose = true;
      window.clearTimeout(retryTimer);
      window.clearTimeout(stableTimer);
      resizeObserver?.disconnect();
      removeResizeListener?.();
      connectRef.current = null;
      termRef.current = null;
      if (socket) {
        socket.onclose = null;
        socket.close();
      }
      termInstance?.dispose();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [url, banner]);

  useEffect(() => {
    const live = termRef.current;
    if (!live) return;
    live.term.options.fontSize = prefs.fontSize;
    live.term.options.theme = theme.theme;
    live.fit.fit();
    live.term.refresh(0, Math.max(0, live.term.rows - 1));
  }, [prefs.fontSize, theme]);

  const changeFont = (delta: number) => {
    setPrefs((current) => ({
      ...current,
      fontSize: Math.min(MAX_FONT, Math.max(MIN_FONT, current.fontSize + delta)),
    }));
  };

  const handleCopy = useCallback(async () => {
    const live = termRef.current;
    if (!live) return;
    const selection = live.term.getSelection();
    if (!selection) {
      toast.info("Select text in the terminal to copy it.");
      return;
    }
    try {
      await navigator.clipboard.writeText(selection);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
      toast.success("Copied selection to clipboard");
    } catch {
      toast.error("Could not access clipboard");
    }
  }, []);

  const handleClear = useCallback(() => {
    const live = termRef.current;
    if (!live) return;
    live.term.clear();
    live.term.focus();
  }, []);

  const iconBtnClass = cn(
    "flex h-6.5 w-6.5 items-center justify-center rounded-md transition disabled:opacity-30 cursor-pointer",
    lightToolbar
      ? "text-stone-600 hover:bg-black/8 hover:text-stone-900"
      : "text-white/60 hover:bg-white/10 hover:text-white",
  );

  return (
    <div
      className={cn(
        "relative flex min-h-0 flex-col overflow-hidden transition-all",
        lightToolbar && "xterm-light",
        fullscreen
          ? "fixed inset-0 z-50 h-screen w-screen rounded-none"
          : (className ?? "h-[24rem]"),
      )}
      style={{ backgroundColor: theme.theme.background }}
    >
      {toolbar && (
        <div
          className={cn(
            "flex h-10 shrink-0 items-center gap-2 border-b px-3 text-[11.5px] select-none",
            lightToolbar
              ? "border-black/10 bg-[#eae5da] text-stone-700"
              : "border-white/8 bg-[#12121a] text-white/75",
          )}
        >
          <div className="hidden items-center gap-1.5 pr-1 sm:flex" aria-hidden="true">
            <span className="h-2.5 w-2.5 rounded-full bg-rose-500/80" />
            <span className="h-2.5 w-2.5 rounded-full bg-amber-400/80" />
            <span className="h-2.5 w-2.5 rounded-full bg-emerald-500/80" />
          </div>

          <TerminalIcon
            className={cn("h-3.5 w-3.5 shrink-0", lightToolbar ? "text-stone-500" : "text-white/45")}
          />
          <span
            className={cn(
              "font-mono text-[12px] font-medium truncate",
              lightToolbar ? "text-stone-900" : "text-white/95",
            )}
          >
            {title ?? "Terminal"}
          </span>
          {subtitle && (
            <span
              className={cn(
                "hidden min-w-0 truncate text-[11px] lg:inline",
                lightToolbar ? "text-stone-500" : "text-white/40",
              )}
            >
              {subtitle}
            </span>
          )}
          <span
            className={cn(
              "inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 text-[10px] font-medium tracking-wide",
              lightToolbar ? STATUS_PILL_LIGHT[status] : STATUS_PILL_DARK[status],
            )}
          >
            <span className={cn("h-1.5 w-1.5 rounded-full", STATUS_DOT[status])} />
            {STATUS_TEXT[status]}
          </span>

          <div className="ml-auto flex items-center gap-0.5">
            <button
              type="button"
              onClick={handleCopy}
              className={iconBtnClass}
              title="Copy selected text"
              aria-label="Copy selected text"
            >
              {copied ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
            </button>
            <button
              type="button"
              onClick={handleClear}
              className={iconBtnClass}
              title="Clear terminal buffer"
              aria-label="Clear terminal buffer"
            >
              <Eraser className="h-3.5 w-3.5" />
            </button>

            <span
              className={cn("mx-1.5 h-4 w-px", lightToolbar ? "bg-black/10" : "bg-white/10")}
            />

            <button
              type="button"
              onClick={() => changeFont(-1)}
              disabled={prefs.fontSize <= MIN_FONT}
              className={iconBtnClass}
              title="Decrease font size"
              aria-label="Decrease terminal font size"
            >
              <Minus className="h-3 w-3" />
            </button>
            <span
              className={cn(
                "w-8 text-center font-mono text-[10.5px] tabular-nums",
                lightToolbar ? "text-stone-500" : "text-white/50",
              )}
            >
              {prefs.fontSize}px
            </span>
            <button
              type="button"
              onClick={() => changeFont(1)}
              disabled={prefs.fontSize >= MAX_FONT}
              className={iconBtnClass}
              title="Increase font size"
              aria-label="Increase terminal font size"
            >
              <Plus className="h-3 w-3" />
            </button>

            <span
              className={cn("mx-1.5 h-4 w-px", lightToolbar ? "bg-black/10" : "bg-white/10")}
            />

            <select
              value={prefs.theme}
              onChange={(event) =>
                setPrefs((current) => ({ ...current, theme: event.target.value }))
              }
              className={cn(
                "h-6.5 rounded-md border px-2 text-[10.5px] font-medium outline-none cursor-pointer transition",
                lightToolbar
                  ? "border-black/15 bg-white/75 text-stone-800 focus:border-black/35"
                  : "border-white/12 bg-white/6 text-white/85 focus:border-white/30",
              )}
              aria-label="Terminal theme"
              title="Terminal theme"
            >
              {Object.entries(THEMES).map(([key, value]) => (
                <option
                  key={key}
                  value={key}
                  className={lightToolbar ? "bg-white text-stone-900" : "bg-[#18181f] text-white"}
                >
                  {value.label}
                </option>
              ))}
            </select>

            <button
              type="button"
              onClick={() => setFullscreen((current) => !current)}
              className={cn(iconBtnClass, "ml-1")}
              title={fullscreen ? "Exit fullscreen (Esc)" : "Expand terminal fullscreen"}
              aria-label={fullscreen ? "Exit fullscreen" : "Expand terminal fullscreen"}
            >
              {fullscreen ? (
                <Minimize2 className="h-3.5 w-3.5" />
              ) : (
                <Maximize2 className="h-3.5 w-3.5" />
              )}
            </button>

            <button
              type="button"
              onClick={() => connectRef.current?.()}
              disabled={status === "connected" || status === "connecting"}
              className={cn(
                "ml-1 flex h-6.5 items-center gap-1 rounded-md px-2 text-[10.5px] font-medium transition disabled:opacity-30 cursor-pointer",
                lightToolbar
                  ? "text-stone-700 hover:bg-black/8 hover:text-stone-950"
                  : "text-white/70 hover:bg-white/10 hover:text-white",
              )}
              title="Reconnect terminal"
            >
              <RotateCw className={cn("h-3 w-3", status === "reconnecting" && "animate-spin")} />
              <span className="hidden sm:inline">Reconnect</span>
            </button>
          </div>
        </div>
      )}

      <div className="relative min-h-0 flex-1">
        <div ref={host} className="h-full w-full" />
        {status === "disconnected" && (
          <div className="absolute inset-0 flex items-center justify-center bg-black/55 backdrop-blur-[2px]">
            <div className="flex flex-col items-center gap-3 rounded-xl border border-white/12 bg-[#16161f]/95 px-6 py-5 text-center shadow-2xl">
              <div className="flex h-10 w-10 items-center justify-center rounded-full border border-rose-500/30 bg-rose-500/15 text-rose-400">
                <WifiOff className="h-5 w-5" />
              </div>
              <div>
                <p className="text-[13.5px] font-semibold text-white">Terminal disconnected</p>
                <p className="mt-0.5 text-[12px] text-white/55">
                  The shell session closed after multiple reconnect attempts.
                </p>
              </div>
              <button
                type="button"
                onClick={() => connectRef.current?.()}
                className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-brand-solid px-3.5 text-[12.5px] font-medium text-white shadow-xs transition hover:brightness-110"
              >
                <RotateCw className="h-3.5 w-3.5" />
                Reconnect session
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
