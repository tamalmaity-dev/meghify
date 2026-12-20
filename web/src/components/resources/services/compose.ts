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

/** One compose service definition parsed from a stack definition. */
export interface ComposeServiceDef {
  name: string;
  image: string;
  restart: string;
}

const SERVICE_BRANDS: Record<string, string> = {
  appwrite: "Appwrite",
  supabase: "Supabase",
  directus: "Directus",
  pocketbase: "PocketBase",
  postgresql: "PostgreSQL",
  postgres: "Postgres",
  clickhouse: "ClickHouse",
  mariadb: "MariaDB",
  mysql: "MySQL",
  redis: "Redis",
  minio: "MinIO",
  envoy: "Envoy",
  kong: "Kong",
  realtime: "Realtime",
  db: "DB",
  api: "API",
};

/** "appwrite-console" -> "Appwrite Console", "supabase-db" -> "Supabase DB". */
export function humanizeServiceName(name: string): string {
  return name
    .split(/[-_\s]+/)
    .filter(Boolean)
    .map((part) => {
      const brand = SERVICE_BRANDS[part.toLowerCase()];
      if (brand) return brand;
      return part.charAt(0).toUpperCase() + part.slice(1);
    })
    .join(" ");
}

/**
 * Parses each compose service's image and restart policy. Values come from
 * the first `image:`/`restart:` key at service level; template defaults
 * (restart unset = Docker default "no") read as empty.
 */
export function parseComposeServices(compose: string): ComposeServiceDef[] {
  const services: ComposeServiceDef[] = [];
  const lines = compose.split(/\r?\n/);
  let inServices = false;
  let serviceIndent = -1;
  let current: ComposeServiceDef | null = null;

  for (const raw of lines) {
    const trimmed = raw.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const indent = indentOf(raw);
    if (indent === 0) {
      inServices = trimmed === "services:";
      serviceIndent = -1;
      current = null;
      continue;
    }
    if (!inServices) continue;
    if (serviceIndent === -1) {
      serviceIndent = indent;
    }
    if (indent === serviceIndent && trimmed.endsWith(":")) {
      current = { name: trimmed.slice(0, -1).replace(/^["']|["']$/g, ""), image: "", restart: "" };
      services.push(current);
      continue;
    }
    if (!current || indent <= serviceIndent) continue;
    if (indent !== serviceIndent + 2) continue;
    if (trimmed.startsWith("image:") && current.image === "") {
      current.image = trimmed.slice("image:".length).trim().replace(/^["']|["']$/g, "");
    } else if (trimmed.startsWith("restart:") && current.restart === "") {
      current.restart = trimmed.slice("restart:".length).trim().replace(/^["']|["']$/g, "");
    }
  }
  return services;
}

/**
 * Rewrites one compose service's image and restart policy in place.
 * Restart "no"/"" removes the line (Compose default); other values are set
 * (inserted after the image line when absent).
 */
export function applyServiceSettings(
  compose: string,
  serviceName: string,
  settings: { image?: string; restart?: string },
): string {
  const lines = compose.split("\n");
  const isBlankOrComment = (idx: number) => {
    const t = lines[idx].trim();
    return t === "" || t.startsWith("#");
  };

  const servicesIdx = lines.findIndex(
    (line) => indentOf(line) === 0 && line.trim() === "services:",
  );
  if (servicesIdx === -1) return compose;

  let servicesEnd = lines.length;
  for (let i = servicesIdx + 1; i < lines.length; i++) {
    if (!isBlankOrComment(i) && indentOf(lines[i]) === 0) {
      servicesEnd = i;
      break;
    }
  }
  let serviceIndent = -1;
  for (let i = servicesIdx + 1; i < servicesEnd; i++) {
    if (!isBlankOrComment(i)) {
      serviceIndent = indentOf(lines[i]);
      break;
    }
  }
  if (serviceIndent === -1) return compose;

  let headerIdx = -1;
  let blockEnd = servicesEnd;
  for (let i = servicesIdx + 1; i < servicesEnd; i++) {
    if (isBlankOrComment(i) || indentOf(lines[i]) !== serviceIndent) continue;
    const name = lines[i].trim().replace(/:\s*$/, "").replace(/^["']|["']$/g, "");
    if (name === serviceName) {
      headerIdx = i;
      continue;
    }
    if (headerIdx !== -1) {
      blockEnd = i;
      break;
    }
  }
  if (headerIdx === -1) return compose;

  const keyIndent = serviceIndent + 2;
  const pad = " ".repeat(keyIndent);
  const findKey = (key: string) => {
    for (let i = headerIdx + 1; i < blockEnd; i++) {
      if (!isBlankOrComment(i) && indentOf(lines[i]) === keyIndent && lines[i].trim().startsWith(key + ":")) {
        return i;
      }
    }
    return -1;
  };

  let imageIdx = findKey("image");
  if (settings.image != null && settings.image.trim() !== "") {
    const value = settings.image.trim();
    if (imageIdx !== -1) {
      lines[imageIdx] = `${pad}image: ${value}`;
    } else {
      imageIdx = headerIdx + 1;
      lines.splice(imageIdx, 0, `${pad}image: ${value}`);
      blockEnd += 1;
    }
  }

  if (settings.restart != null) {
    const restartIdx = findKey("restart");
    const value = settings.restart.trim();
    if (value === "" || value === "no") {
      if (restartIdx !== -1) lines.splice(restartIdx, 1);
    } else if (restartIdx !== -1) {
      lines[restartIdx] = `${pad}restart: ${value}`;
    } else {
      const insertAt = imageIdx !== -1 ? imageIdx + 1 : headerIdx + 1;
      lines.splice(insertAt, 0, `${pad}restart: ${value}`);
    }
  }
  return lines.join("\n");
}

/**
 * Renames one compose service: its header key plus `depends_on`/`links`
 * references (list items and mapping keys). Returns the compose unchanged
 * when the service is not found or the new name is invalid/duplicate.
 */
export function applyServiceRename(compose: string, oldName: string, newName: string): string {
  const next = newName.trim();
  if (!next || next === oldName || !/^[A-Za-z0-9_-]+$/.test(next)) return compose;
  const lines = compose.split("\n");
  const isBlankOrComment = (idx: number) => {
    const t = lines[idx].trim();
    return t === "" || t.startsWith("#");
  };
  const servicesIdx = lines.findIndex(
    (line) => indentOf(line) === 0 && line.trim() === "services:",
  );
  if (servicesIdx === -1) return compose;
  let servicesEnd = lines.length;
  for (let i = servicesIdx + 1; i < lines.length; i++) {
    if (!isBlankOrComment(i) && indentOf(lines[i]) === 0) {
      servicesEnd = i;
      break;
    }
  }
  let serviceIndent = -1;
  for (let i = servicesIdx + 1; i < servicesEnd; i++) {
    if (!isBlankOrComment(i)) {
      serviceIndent = indentOf(lines[i]);
      break;
    }
  }
  if (serviceIndent === -1) return compose;

  // Reject duplicates against existing service names.
  for (let i = servicesIdx + 1; i < servicesEnd; i++) {
    if (isBlankOrComment(i) || indentOf(lines[i]) !== serviceIndent) continue;
    const name = lines[i].trim().replace(/:\s*$/, "").replace(/^["']|["']$/g, "");
    if (name === next) return compose;
  }

  let renamed = false;
  let dependsIndent = -1;
  for (let i = servicesIdx + 1; i < servicesEnd; i++) {
    if (isBlankOrComment(i)) continue;
    const line = lines[i];
    const indent = indentOf(line);
    const trimmed = line.trim();
    if (indent === serviceIndent && trimmed.endsWith(":")) {
      dependsIndent = -1;
      const name = trimmed.slice(0, -1).replace(/^["']|["']$/g, "");
      if (name === oldName) {
        lines[i] = line.replace(name, next);
        renamed = true;
      }
      continue;
    }
    if (trimmed === "depends_on:" || trimmed === "links:") {
      dependsIndent = indent;
      continue;
    }
    if (dependsIndent >= 0 && indent > dependsIndent) {
      if (trimmed === "- " + oldName) {
        lines[i] = line.replace("- " + oldName, "- " + next);
      } else if (
        indent === dependsIndent + 2 &&
        trimmed.replace(/:\s*$/, "").replace(/^["']|["']$/g, "") === oldName &&
        trimmed.endsWith(":")
      ) {
        lines[i] = line.replace(oldName, next);
      }
      continue;
    }
    if (indent <= dependsIndent) dependsIndent = -1;
  }
  return renamed ? lines.join("\n") : compose;
}
