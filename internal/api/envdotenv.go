package api

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// This file implements the Developer View raw-text editor for environment
// variables: one KEY=value per line, pasted or edited as a block and saved as
// the application's complete variable set.
//
// A variable is available at runtime by default. A flag comment directly
// above a line changes that:
//
//	# meghify: build=true secret=true
//	API_KEY=abc123
//
// "coolify:" is accepted as an alias prefix so exports from a Coolify panel
// paste cleanly. Inline comments on unquoted values ("KEY=value # note") are
// stripped, matching common .env files.

var envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envEntry is one parsed logical variable before it expands into build and/or
// runtime rows.
type envEntry struct {
	Key     string
	Value   string
	Build   bool
	Runtime bool
	Secret  bool
}

// envRow is one stored variable with its plaintext value.
type envRow struct {
	Key      string
	Value    string
	IsBuild  bool
	IsSecret bool
}

type envFlags struct {
	build   bool
	runtime bool
	secret  bool
	set     bool
}

// parseEnvText parses raw .env text. It returns every problem it found, each
// prefixed with its 1-based line number, so the caller can reject the whole
// save instead of silently dropping lines.
func parseEnvText(text string) ([]envEntry, []string) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var entries []envEntry
	var errs []string
	var pending envFlags
	pendingInvalid := false

	for i := 0; i < len(lines); i++ {
		lineNo := i + 1
		raw := strings.TrimSuffix(lines[i], "\r")
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if flags, ok, err := parseEnvFlagComment(trimmed); ok {
				if err != "" {
					errs = append(errs, fmt.Sprintf("line %d: %s", lineNo, err))
					pendingInvalid = true
				} else {
					pending = flags
				}
			}
			continue
		}
		if pendingInvalid {
			// The flag comment above was rejected; do not guess at defaults.
			errs = append(errs, fmt.Sprintf("line %d: variable could not be read because the flag comment above is invalid", lineNo))
			pendingInvalid = false
			pending = envFlags{}
			continue
		}

		body := strings.TrimSpace(strings.TrimPrefix(trimmed, "export "))
		eq := strings.Index(body, "=")
		if eq < 0 {
			errs = append(errs, fmt.Sprintf("line %d: expected KEY=value", lineNo))
			pending = envFlags{}
			continue
		}
		key := strings.TrimSpace(body[:eq])
		if !envKeyPattern.MatchString(key) {
			errs = append(errs, fmt.Sprintf("line %d: invalid variable name %q", lineNo, key))
			pending = envFlags{}
			continue
		}

		value, consumed, problem := parseEnvValue(body[eq+1:], lines, i)
		if problem != "" {
			errs = append(errs, fmt.Sprintf("line %d: %s", lineNo, problem))
			pending = envFlags{}
			continue
		}
		i += consumed

		flags := envFlags{runtime: true}
		if pending.set {
			flags = pending
		}
		if !flags.build && !flags.runtime {
			errs = append(errs, fmt.Sprintf("line %d: %s is neither build-time nor runtime; set build=true or runtime=true", lineNo, key))
			pending = envFlags{}
			continue
		}
		entries = append(entries, envEntry{
			Key: key, Value: value,
			Build: flags.build, Runtime: flags.runtime, Secret: flags.secret,
		})
		pending = envFlags{}
	}
	return entries, errs
}

// parseEnvFlagComment reports whether a comment line carries env flags.
// A bare "literal" token (Coolify's spelling) is accepted and ignored:
// Meghify always stores the literal value.
func parseEnvFlagComment(trimmed string) (envFlags, bool, string) {
	content := strings.TrimSpace(strings.TrimPrefix(trimmed, "#"))
	lower := strings.ToLower(content)
	var rest string
	for _, prefix := range []string{"meghify:", "coolify:"} {
		if strings.HasPrefix(lower, prefix) {
			rest = content[len(prefix):]
			break
		}
	}
	if rest == "" && !strings.HasPrefix(lower, "meghify:") && !strings.HasPrefix(lower, "coolify:") {
		return envFlags{}, false, ""
	}

	flags := envFlags{runtime: true, set: true}
	for _, token := range strings.Fields(rest) {
		if token == "literal" {
			continue
		}
		name, rawValue, found := strings.Cut(token, "=")
		if !found {
			return flags, true, fmt.Sprintf("unknown flag %q", token)
		}
		value, err := parseEnvFlagValue(rawValue)
		if err != nil {
			return flags, true, fmt.Sprintf("flag %s: %s", name, err)
		}
		switch strings.ToLower(name) {
		case "build", "buildtime":
			flags.build = value
		case "runtime":
			flags.runtime = value
		case "secret":
			flags.secret = value
		case "literal", "multiline":
			// Accepted for Coolify compatibility; values are always literal here.
		default:
			return flags, true, fmt.Sprintf("unknown flag %q", name)
		}
	}
	return flags, true, ""
}

func parseEnvFlagValue(raw string) (bool, error) {
	switch strings.ToLower(raw) {
	case "yes", "on":
		return true, nil
	case "no", "off":
		return false, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("invalid boolean %q", raw)
	}
	return value, nil
}

// parseEnvValue reads the text after "=". Quoted values may span lines until
// their closing quote; consumed counts the extra lines used. Unquoted values
// lose an inline " # comment" suffix.
func parseEnvValue(rest string, lines []string, start int) (string, int, string) {
	value := strings.TrimLeft(rest, " \t")
	if value == "" {
		return "", 0, ""
	}

	if quote := value[0]; quote == '"' || quote == '\'' {
		// Accumulate the raw text first and decode once, so an escape or a
		// quote split across lines is still handled correctly.
		joined := value[1:]
		consumed := 0
		for {
			if end, ok := scanQuotedValue(joined, quote); ok {
				return end, consumed, ""
			}
			if start+consumed+1 >= len(lines) {
				return "", consumed, "unterminated quoted value"
			}
			consumed++
			joined += "\n" + strings.TrimSuffix(lines[start+consumed], "\r")
		}
	}

	if cut := indexInlineComment(value); cut >= 0 {
		value = value[:cut]
	}
	return strings.TrimSpace(value), 0, ""
}

// scanQuotedValue returns the decoded value when the closing quote is on this
// fragment. Anything after the closing quote (an inline comment) is ignored.
func scanQuotedValue(fragment string, quote byte) (string, bool) {
	for i := 0; i < len(fragment); i++ {
		if quote == '"' && fragment[i] == '\\' {
			i++
			continue
		}
		if fragment[i] == quote {
			return decodeQuoted(fragment[:i], quote), true
		}
	}
	return "", false
}

func decodeQuoted(value string, quote byte) string {
	if quote == '\'' {
		return value
	}
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' && i+1 < len(value) {
			switch value[i+1] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '\\':
				b.WriteByte('\\')
			case '"':
				b.WriteByte('"')
			case '$':
				b.WriteByte('$')
			default:
				b.WriteByte(value[i])
				b.WriteByte(value[i+1])
			}
			i++
			continue
		}
		b.WriteByte(value[i])
	}
	return b.String()
}

// indexInlineComment finds a " #" (or tab) comment start in an unquoted value.
func indexInlineComment(value string) int {
	for i := 0; i+1 < len(value); i++ {
		if (value[i] == ' ' || value[i] == '\t') && value[i+1] == '#' {
			return i
		}
	}
	return -1
}

// expandEnvEntries turns logical entries into stored rows. A variable flagged
// for both phases becomes two rows; when the same key+phase appears twice the
// later line wins.
func expandEnvEntries(entries []envEntry) []envRow {
	rows := make(map[string]envRow)
	var order []string
	put := func(row envRow) {
		id := row.Key + "\x00" + strconv.FormatBool(row.IsBuild)
		if _, seen := rows[id]; !seen {
			order = append(order, id)
		}
		rows[id] = row
	}
	for _, entry := range entries {
		if entry.Build {
			put(envRow{Key: entry.Key, Value: entry.Value, IsBuild: true, IsSecret: entry.Secret})
		}
		if entry.Runtime {
			put(envRow{Key: entry.Key, Value: entry.Value, IsBuild: false, IsSecret: entry.Secret})
		}
	}
	out := make([]envRow, 0, len(order))
	for _, id := range order {
		out = append(out, rows[id])
	}
	sortEnvRows(out)
	return out
}

func sortEnvRows(rows []envRow) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Key != rows[j].Key {
			return rows[i].Key < rows[j].Key
		}
		if rows[i].IsBuild != rows[j].IsBuild {
			return rows[i].IsBuild // build row first
		}
		return false
	})
}

// renderEnvText renders stored rows back into raw .env text for the Developer
// View. Flag comments are emitted only where the defaults would not reproduce
// the row, so ordinary variables stay clean KEY=value lines.
func renderEnvText(rows []envRow) string {
	sorted := append([]envRow(nil), rows...)
	sortEnvRows(sorted)

	var b strings.Builder
	for i := 0; i < len(sorted); {
		key := sorted[i].Key
		var buildRow, runtimeRow *envRow
		for i < len(sorted) && sorted[i].Key == key {
			row := sorted[i]
			if row.IsBuild {
				buildRow = &row
			} else {
				runtimeRow = &row
			}
			i++
		}
		writeEnvRow(&b, key, buildRow, runtimeRow)
	}
	return b.String()
}

func writeEnvRow(b *strings.Builder, key string, buildRow, runtimeRow *envRow) {
	flagLine := func(parts ...string) {
		b.WriteString("# meghify: ")
		b.WriteString(strings.Join(parts, " "))
		b.WriteString("\n")
	}
	writeLine := func(row *envRow) {
		b.WriteString(key)
		b.WriteString("=")
		b.WriteString(renderEnvValue(row.Value))
		b.WriteString("\n")
	}

	switch {
	case buildRow != nil && runtimeRow != nil:
		if buildRow.Value == runtimeRow.Value && buildRow.IsSecret == runtimeRow.IsSecret {
			parts := []string{"build=true"}
			if buildRow.IsSecret {
				parts = append(parts, "secret=true")
			}
			flagLine(parts...)
			writeLine(buildRow)
			return
		}
		parts := []string{"build=true", "runtime=false"}
		if buildRow.IsSecret {
			parts = append(parts, "secret=true")
		}
		flagLine(parts...)
		writeLine(buildRow)
		if runtimeRow.IsSecret {
			flagLine("secret=true")
		}
		writeLine(runtimeRow)
	case buildRow != nil:
		parts := []string{"build=true", "runtime=false"}
		if buildRow.IsSecret {
			parts = append(parts, "secret=true")
		}
		flagLine(parts...)
		writeLine(buildRow)
	default:
		if runtimeRow.IsSecret {
			flagLine("secret=true")
		}
		writeLine(runtimeRow)
	}
}

// renderEnvValue quotes a value only when a plain rendering would not parse
// back to the same string.
func renderEnvValue(value string) string {
	if value == "" {
		return ""
	}
	needsQuote := strings.ContainsAny(value, "\n\r\t\"'") ||
		strings.HasPrefix(value, " ") || strings.HasSuffix(value, " ") ||
		strings.Contains(value, " #") || strings.Contains(value, "\t#") ||
		strings.HasPrefix(value, "#")
	if !needsQuote {
		return value
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(value[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}
