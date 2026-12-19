import { useEffect, useRef, useState } from "react";
import { Download, RefreshCw, Search } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Dropdown } from "@/components/ui/dropdown";
import { TableToolbar } from "@/components/ui/table";
import { cn } from "@/lib/utils";

const ANSI_ESCAPE_RE = /\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]/g;

/** Removes terminal ANSI color/formatting codes so logs render cleanly. */
function stripAnsi(text: string): string {
  return text.replace(ANSI_ESCAPE_RE, "");
}

const LOG_TIMESTAMP_PREFIX =
  /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?)\s+/;

/** Splits a leading RFC3339 timestamp (Docker log timestamps) from the message. */
function splitLogTimestamp(line: string): { ts: string | null; rest: string } {
  const match = LOG_TIMESTAMP_PREFIX.exec(line);
  return match ? { ts: match[1], rest: line.slice(match[0].length) } : { ts: null, rest: line };
}

const LOG_MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** Human-readable log timestamp: 2026-Dec-08 18:46:57 (browser-local time). */
function formatLogTimestamp(ts: string): string {
  const date = new Date(ts);
  if (Number.isNaN(date.getTime())) return ts;
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${LOG_MONTHS[date.getMonth()]}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

/** The line as shown in the viewer/download for the current toggle state. */
function visibleLogLine(line: string, showTimestamps: boolean): string {
  const clean = stripAnsi(line);
  const { ts, rest } = splitLogTimestamp(clean);
  if (!ts) return clean;
  return showTimestamps ? `${formatLogTimestamp(ts)} ${rest}` : rest;
}

function initialShowTimestamps(): boolean {
  try {
    return window.localStorage.getItem("meghify.log-timestamps") === "1";
  } catch {
    return false;
  }
}

function TimestampsToggle({
  checked,
  onChange,
}: {
  checked: boolean;
  onChange: (value: boolean) => void;
}) {
  return (
    <label className="flex items-center gap-1.5 text-[11px] text-muted" title="Show or hide the timestamp at the start of each line">
      <input
        type="checkbox"
        checked={checked}
        onChange={(event) => onChange(event.target.checked)}
      />
      Timestamps
    </label>
  );
}

const logTone = (line: string): string => {
  if (line.startsWith("[x]")) return "text-rose-400";
  if (line.startsWith("[ok]")) return "text-emerald-400";
  if (line.startsWith("[!]")) return "text-amber-300";
  if (line.startsWith("[*]")) return "text-violet-400";
  return "text-zinc-200";
};

/** Splits a line so every occurrence of the needle can be highlighted. */
function highlight(line: string, needle: string): string[] {
  const lower = line.toLowerCase();
  const parts: string[] = [];
  let index = 0;
  for (;;) {
    const found = lower.indexOf(needle, index);
    if (found < 0) {
      parts.push(line.slice(index));
      return parts;
    }
    parts.push(line.slice(index, found), line.slice(found, found + needle.length));
    index = found + needle.length;
  }
}

/** One log line with search highlighting and optional timestamp. */
function LogLine({
  line,
  needle,
  showTimestamps,
}: {
  line: string;
  needle: string;
  showTimestamps: boolean;
}) {
  const { ts, rest } = splitLogTimestamp(stripAnsi(line));
  const match = needle !== "" && rest.toLowerCase().includes(needle);
  const parts = match ? highlight(rest, needle) : [rest];
  return (
    <div className={cn(logTone(rest), needle !== "" && !match && "opacity-40")}>
      {showTimestamps && ts && <span className="text-zinc-500">{formatLogTimestamp(ts)} </span>}
      {parts.map((part, index) =>
        index % 2 === 1 ? (
          <mark key={index} className="rounded-sm bg-amber-400/35 px-0.5 text-white">
            {part}
          </mark>
        ) : (
          <span key={index}>{part}</span>
        ),
      )}
    </div>
  );
}

/**
 * Streaming container log viewer (the application Runtime logs experience,
 * generalised): search with match count + highlighting, timestamps toggle,
 * tail-size select, live-follow switch, reload and download. `logsPath` is
 * the full API path (including /api) serving text/plain log streams.
 */
export function RuntimeLogs({
  logsPath,
  running,
  title = "Runtime logs",
  downloadName = "runtime.log",
  notRunningLabel,
  container,
}: {
  logsPath: string;
  running: boolean;
  title?: string;
  downloadName?: string;
  notRunningLabel?: string;
  container?: string;
}) {
  const [lines, setLines] = useState<string[]>([]);
  const [tail, setTail] = useState("500");
  const [follow, setFollow] = useState(true);
  const [showTimestamps, setShowTimestampsState] = useState(initialShowTimestamps);
  const setShowTimestamps = (value: boolean) => {
    setShowTimestampsState(value);
    try {
      window.localStorage.setItem("meghify.log-timestamps", value ? "1" : "0");
    } catch {
      // ignore
    }
  };
  const [query, setQuery] = useState("");
  const [reload, setReload] = useState(0);
  const [error, setError] = useState("");
  const bottom = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setLines([]);
    setError("");
    const controller = new AbortController();
    (async () => {
      try {
        const response = await fetch(
          `${logsPath}?timestamps=1&tail=${encodeURIComponent(tail)}${follow ? "&follow=1" : ""}${
            container ? `&container=${encodeURIComponent(container)}` : ""
          }`,
          { credentials: "same-origin", signal: controller.signal },
        );
        if (!response.ok) {
          let message = `request failed with ${response.status}`;
          try {
            const body = (await response.json()) as { error?: string };
            if (body.error) message = body.error;
          } catch {
            // Keep the generic message for non-JSON errors.
          }
          setError(message);
          return;
        }
        if (!response.body) return;
        const reader = response.body.getReader();
        const decoder = new TextDecoder();
        let buffer = "";
        for (;;) {
          const { value, done } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          const parts = buffer.split("\n");
          buffer = parts.pop() ?? "";
          if (parts.length > 0) setLines((current) => [...current, ...parts]);
        }
        if (buffer !== "") setLines((current) => [...current, buffer]);
      } catch {
        // Aborted on unmount or by a control change; the next effect retries.
      }
    })();
    return () => controller.abort();
  }, [logsPath, tail, follow, reload, container]);

  const needle = query.trim().toLowerCase();
  const matches = needle
    ? lines.filter((line) => splitLogTimestamp(line).rest.toLowerCase().includes(needle)).length
    : 0;

  useEffect(() => {
    if (!needle) bottom.current?.scrollIntoView({ block: "end" });
  }, [lines, needle]);

  const download = () => {
    const visible = lines.map((line) => visibleLogLine(line, showTimestamps));
    const blob = new Blob([visible.join("\n")], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = downloadName;
    anchor.click();
    URL.revokeObjectURL(url);
  };

  return (
    <Card className="overflow-hidden">
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        {!running && (
          <span className="text-[11px] font-medium text-warn">
            {notRunningLabel ?? "container is not running"}
          </span>
        )}
      </CardHeader>
      <CardContent className="p-0">
        <TableToolbar
          left={
            <div className="relative max-w-sm">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
              <Input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="Find in logs"
                className="pl-8"
              />
            </div>
          }
          right={
            <>
              {needle && (
                <span className="text-[11px] text-muted">
                  {matches === 1 ? "1 match" : `${matches} matches`}
                </span>
              )}
              <label className="flex items-center gap-1.5 text-[11px] text-muted">
                <input
                  type="checkbox"
                  checked={follow}
                  disabled={!running}
                  onChange={(event) => setFollow(event.target.checked)}
                />
                Stream live
              </label>
              <TimestampsToggle checked={showTimestamps} onChange={setShowTimestamps} />
              <Dropdown
                value={tail}
                onChange={setTail}
                ariaLabel="Log lines"
                size="sm"
                className="w-30"
                options={[
                  { value: "100", label: "100 lines" },
                  { value: "500", label: "500 lines" },
                  { value: "2000", label: "2000 lines" },
                  { value: "all", label: "All lines" },
                ]}
              />
              <Button
                variant="ghost"
                size="icon"
                title="Reload the log"
                onClick={() => setReload((value) => value + 1)}
              >
                <RefreshCw className="h-3.5 w-3.5" />
              </Button>
              <Button
                variant="ghost"
                size="icon"
                title="Download the log"
                onClick={download}
                disabled={lines.length === 0}
              >
                <Download className="h-3.5 w-3.5" />
              </Button>
            </>
          }
        />
        <pre className="max-h-[26rem] overflow-auto rounded-b-xl bg-[#0f1117] p-3.5 font-mono text-[11px] leading-relaxed text-zinc-200">
          {error !== "" && <div className="text-rose-400">{error}</div>}
          {lines.length === 0 && error === "" && (
            <div className="text-zinc-400">
              {running
                ? follow
                  ? "Streaming — output appears as the container writes it."
                  : "No output in the selected window."
                : "No log output yet — start the database to produce logs."}
            </div>
          )}
          {lines.map((line, index) => (
            <LogLine key={index} line={line} needle={needle} showTimestamps={showTimestamps} />
          ))}
          <div ref={bottom} />
        </pre>
      </CardContent>
    </Card>
  );
}
