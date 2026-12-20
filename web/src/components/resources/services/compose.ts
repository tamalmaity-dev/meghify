/**
 * Compose text helpers for the service page: env parsing (both styles),
 * database-credential extraction, volume parsing, and rewriting env blocks
 * from the Developer View. Pure string functions — no React, unit-testable.
 */

/** One environment variable parsed out of a compose stack. */
export interface ParsedEnvEntry {
  service: string;
  key: string;
  value: string;
  sensitive: boolean;
}

const SENSITIVE_KEY_RE = /PASS|SECRET|KEY|TOKEN|CERT|CREDENTIAL|AUTH|PRIVATE/i;

/** Extracts environment variables from a rendered Docker Compose YAML string. */
export function parseComposeEnv(compose: string): ParsedEnvEntry[] {
  const entries: ParsedEnvEntry[] = [];
  const lines = compose.split(/\r?\n/);
  let inServices = false;
  let currentService = "";
  let serviceIndent = -1;
  let inEnv = false;
  let envIndent = -1;

  for (const raw of lines) {
    if (!raw.trim() || raw.trim().startsWith("#")) continue;
    const indent = raw.search(/\S/);
    const trimmed = raw.trim();

    if (indent === 0) {
      inServices = trimmed === "services:";
      inEnv = false;
      currentService = "";
      serviceIndent = -1;
      continue;
    }
    if (!inServices) continue;

    if (serviceIndent === -1 && trimmed.endsWith(":")) {
      serviceIndent = indent;
      currentService = trimmed.slice(0, -1);
      inEnv = false;
      continue;
    }
    if (indent === serviceIndent && trimmed.endsWith(":")) {
      currentService = trimmed.slice(0, -1);
      inEnv = false;
      continue;
    }
    if (trimmed === "environment:") {
      inEnv = true;
      envIndent = indent;
      continue;
    }
    if (inEnv && indent <= envIndent) {
      inEnv = false;
    }
    if (!inEnv) continue;

    let k = "";
    let v = "";
    if (trimmed.startsWith("- ")) {
      const pair = trimmed.slice(2).replace(/^["']|["']$/g, "");
      const eq = pair.indexOf("=");
      if (eq > 0) {
        k = pair.slice(0, eq).trim();
        v = pair.slice(eq + 1).trim();
      }
    } else {
      const colon = trimmed.indexOf(":");
      if (colon > 0) {
        k = trimmed.slice(0, colon).trim();
        v = trimmed.slice(colon + 1).trim().replace(/^["']|["']$/g, "");
      }
    }
    if (k) {
      entries.push({
        service: currentService || "service",
        key: k,
        value: v,
        sensitive: SENSITIVE_KEY_RE.test(k) || v === "REDACTED" || v === "••••••••",
      });
    }
  }
  return entries;
}

/**
 * Parses the editable Developer View text (`# service` group headers with
 * KEY=value lines) into per-service desired env entries. Later duplicates
 * of a key win; lines outside any group are ignored.
 */
export function parseDeveloperEnv(text: string): Map<string, { key: string; value: string }[]> {
  const groups = new Map<string, Map<string, string>>();
  let current = "";
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (!line) continue;
    if (line.startsWith("#")) {
      current = line.replace(/^#+\s*/, "").trim();
      continue;
    }
    const eq = line.indexOf("=");
    if (!current || eq <= 0) continue;
    const key = line.slice(0, eq).trim();
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) continue;
    const value = line.slice(eq + 1).trim();
    let group = groups.get(current);
    if (!group) {
      group = new Map();
      groups.set(current, group);
    }
    group.set(key, value);
  }
  const out = new Map<string, { key: string; value: string }[]>();
  for (const [service, entries] of groups) {
    out.set(
      service,
      Array.from(entries, ([key, value]) => ({ key, value })),
    );
  }
  return out;
}

/** Renders one env value as a YAML-safe plain or single-quoted scalar. */
function yamlEnvScalar(value: string): string {
  if (value === "") return "";
  if (/:\s|\s#|^[\s\-?:,\[\]{}#&*!|>'"%@`]/.test(value)) {
    return `'${value.replace(/'/g, "''")}'`;
  }
  return value;
}

function indentOf(line: string): number {
  const match = line.match(/^\s*/);
  return match ? match[0].length : 0;
}

/**
 * Rewrites each listed service's `environment:` block in a compose text to
 * match the desired entries (added keys appended, removed lines dropped),
 * preserving the block's existing list (`- K=V`) or map (`K: V`) style and
 * indentation. Services absent from `desired` are left untouched.
 */
export function applyEnvEntriesToCompose(
  compose: string,
  desired: Map<string, { key: string; value: string }[]>,
): string {
  const lines = compose.split("\n");
  const indentOfLine = (idx: number) => indentOf(lines[idx] ?? "");
  const isBlankOrComment = (idx: number) => {
    const t = (lines[idx] ?? "").trim();
    return t === "" || t.startsWith("#");
  };

  const servicesIdx = lines.findIndex(
    (line) => indentOf(line) === 0 && line.trim() === "services:",
  );
  if (servicesIdx === -1) return compose;

  let servicesEnd = lines.length;
  for (let i = servicesIdx + 1; i < lines.length; i++) {
    if (!isBlankOrComment(i) && indentOfLine(i) === 0) {
      servicesEnd = i;
      break;
    }
  }

  // Service headers sit at the first indented level below `services:`.
  let serviceIndent = -1;
  for (let i = servicesIdx + 1; i < servicesEnd; i++) {
    if (!isBlankOrComment(i)) {
      serviceIndent = indentOfLine(i);
      break;
    }
  }
  if (serviceIndent === -1) return compose;

  interface Block {
    name: string;
    start: number;
    end: number;
  }
  const blocks: Block[] = [];
  for (let i = servicesIdx + 1; i < servicesEnd; i++) {
    if (isBlankOrComment(i) || indentOfLine(i) !== serviceIndent) continue;
    const header = lines[i].trim().replace(/:\s*$/, "").replace(/^["']|["']$/g, "");
    if (!header || header.includes(" ")) continue;
    if (blocks.length > 0) blocks[blocks.length - 1].end = i;
    blocks.push({ name: header, start: i, end: servicesEnd });
  }
  if (blocks.length === 0) return compose;

  const formatEntries = (
    entries: { key: string; value: string }[],
    style: "list" | "map",
    indent: number,
  ) =>
    entries.map((entry) =>
      style === "list"
        ? `${" ".repeat(indent)}- ${entry.key}=${yamlEnvScalar(entry.value)}`
        : `${" ".repeat(indent)}${entry.key}: ${yamlEnvScalar(entry.value)}`.trimEnd(),
    );

  // Rewrite from the last block backwards so indices stay valid.
  for (let b = blocks.length - 1; b >= 0; b--) {
    const block = blocks[b];
    const wanted = desired.get(block.name);
    if (!wanted) continue;

    let envIdx = -1;
    for (let i = block.start + 1; i < block.end; i++) {
      if (!isBlankOrComment(i) && lines[i].trim() === "environment:") {
        envIdx = i;
        break;
      }
    }

    if (envIdx === -1) {
      const envIndent = serviceIndent + 2;
      lines.splice(
        block.end,
        0,
        `${" ".repeat(envIndent)}environment:`,
        ...formatEntries(wanted, "list", envIndent + 2),
      );
      continue;
    }

    const envIndent = indentOfLine(envIdx);
    let entryIndent = envIndent + 2;
    let style: "list" | "map" = "list";
    let blockEnd = envIdx + 1;
    for (let i = envIdx + 1; i < block.end; i++) {
      if (isBlankOrComment(i)) {
        blockEnd = i + 1;
        continue;
      }
      if (indentOfLine(i) <= envIndent) break;
      if (i === envIdx + 1 || entryIndent === envIndent + 2) {
        entryIndent = indentOfLine(i);
        style = lines[i].trim().startsWith("-") ? "list" : "map";
      }
      blockEnd = i + 1;
    }
    lines.splice(
      envIdx + 1,
      blockEnd - envIdx - 1,
      ...formatEntries(wanted, style, entryIndent),
    );
  }
  return lines.join("\n");
}

export interface DatabaseCredItem {
  id: string;
  label: string;
  value: string;
  secret: boolean;
}

const DB_CRED_MATCHERS: {
  key: RegExp;
  label: (service: string) => string;
  secret: boolean;
}[] = [
  { key: /^POSTGRES_USER$/i, label: () => "PostgreSQL - User", secret: false },
  { key: /^POSTGRES_PASSWORD$/i, label: () => "PostgreSQL - Password", secret: true },
  { key: /^(MARIADB_USER|MYSQL_USER)$/i, label: () => "MariaDB / MySQL - User", secret: false },
  { key: /^(MARIADB_PASSWORD|MYSQL_PASSWORD)$/i, label: () => "MariaDB / MySQL - Password", secret: true },
  { key: /^(MARIADB_ROOT_PASSWORD|MYSQL_ROOT_PASSWORD)$/i, label: () => "MariaDB / MySQL - Root Password", secret: true },
  { key: /^_APP_DB_USER$/i, label: () => "Database - User", secret: false },
  { key: /^_APP_DB_PASS$/i, label: () => "Database - Password", secret: true },
  { key: /^_APP_DB_ROOT_PASS$/i, label: () => "Database - Root Password", secret: true },
  { key: /^CLICKHOUSE_USER$/i, label: () => "ClickHouse - User", secret: false },
  { key: /^CLICKHOUSE_PASSWORD$/i, label: () => "ClickHouse - Password", secret: true },
  { key: /^(REDIS_PASSWORD|_APP_REDIS_PASS)$/i, label: () => "Redis - Password", secret: true },
];

/** Extracts database username/password entries from parsed compose env vars. */
export function extractDatabaseCredentials(entries: ParsedEnvEntry[]): DatabaseCredItem[] {
  const seen = new Set<string>();
  const out: DatabaseCredItem[] = [];
  for (const matcher of DB_CRED_MATCHERS) {
    for (const entry of entries) {
      if (!matcher.key.test(entry.key)) continue;
      const val = entry.value.trim();
      if (!val || /^\$\{.*\}$/.test(val)) continue;
      const label = matcher.label(entry.service);
      if (seen.has(label)) continue;
      seen.add(label);
      out.push({
        id: `${entry.service}:${entry.key}`,
        label,
        value: val,
        secret: matcher.secret,
      });
    }
  }
  return out;
}

export interface ParsedVolumeMount {
  service: string;
  source: string;
  target: string;
  kind: "named volume" | "bind mount";
}

/** Extracts volume mounts from a rendered Docker Compose YAML string. */
export function parseComposeVolumes(compose: string): ParsedVolumeMount[] {
  const mounts: ParsedVolumeMount[] = [];
  const lines = compose.split(/\r?\n/);
  let inServices = false;
  let currentService = "";
  let serviceIndent = -1;
  let inVolumes = false;
  let volumesIndent = -1;

  for (const raw of lines) {
    if (!raw.trim() || raw.trim().startsWith("#")) continue;
    const indent = raw.search(/\S/);
    const trimmed = raw.trim();

    if (indent === 0) {
      inServices = trimmed === "services:";
      inVolumes = false;
      currentService = "";
      serviceIndent = -1;
      continue;
    }
    if (!inServices) continue;

    if (serviceIndent === -1 && trimmed.endsWith(":")) {
      serviceIndent = indent;
      currentService = trimmed.slice(0, -1);
      inVolumes = false;
      continue;
    }
    if (indent === serviceIndent && trimmed.endsWith(":")) {
      currentService = trimmed.slice(0, -1);
      inVolumes = false;
      continue;
    }
    if (trimmed === "volumes:") {
      inVolumes = true;
      volumesIndent = indent;
      continue;
    }
    if (inVolumes && indent <= volumesIndent) {
      inVolumes = false;
    }
    if (inVolumes && trimmed.startsWith("- ")) {
      const spec = trimmed.slice(2).replace(/^["']|["']$/g, "").trim();
      const parts = spec.split(":");
      if (parts.length >= 2) {
        const source = parts[0].trim();
        const target = parts[1].trim();
        const isBind =
          source.startsWith("/") || source.startsWith(".") || source.startsWith("~");
        mounts.push({
          service: currentService || "service",
          source,
          target,
          kind: isBind ? "bind mount" : "named volume",
        });
      }
    }
  }
  return mounts;
}
