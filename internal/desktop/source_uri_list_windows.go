package desktop

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/source"
)

// parseManual returns the parsed URI record or the precise parse error code so the
// desktop binding can explain why a link was rejected instead of a generic
// "invalid input".
func parseManual(draft ManualDefinitionDraft) (source.Record, string) {
	name := strings.TrimSpace(draft.Name)
	if !validManualName(name) || len(draft.URI) > 8192 {
		return source.Record{}, "INVALID_INPUT"
	}
	record, code := parseSingleURI(draft.URI)
	if code != "" {
		return source.Record{}, code
	}
	record.Name = name
	return record, ""
}

func parseSingleURI(text string) (source.Record, string) {
	input := sourceinput.Parse([]byte(text))
	if input.Format == "uri" && len(input.Records) == 1 && input.Records[0].State == source.Complete {
		return input.Records[0], ""
	}
	if len(input.Records) == 1 && input.Records[0].Code != "" {
		return source.Record{}, input.Records[0].Code
	}
	if input.Code != "" {
		return source.Record{}, input.Code
	}
	return source.Record{}, "INVALID_INPUT"
}

func validManualName(name string) bool {
	return name != "" && len(name) <= 160 && !strings.ContainsFunc(name, unicode.IsControl) && !strings.Contains(name, "://")
}

func manualParseMessage(code string) string {
	switch code {
	case "", "INVALID_INPUT":
		return "请输入有效的名称和单条节点链接。"
	case "UNSUPPORTED_ANYTLS_OPTIONS":
		return "该 anytls 链接包含暂不支持的参数。"
	case "INVALID_ANYTLS_OPTIONS":
		return "anytls 参数无效，请检查 udp 与空闲会话设置。"
	case "INVALID_TLS_OPTIONS":
		return "TLS 参数无效，请检查 insecure、alpn 与 sni。"
	case "INVALID_ENDPOINT":
		return "节点地址或端口无效。"
	case "INVALID_URI":
		return "节点链接格式不正确。"
	case "UNSUPPORTED_PROTOCOL":
		return "暂不支持该节点协议。"
	case "DUPLICATE_DEFINITION":
		return "该连接已存在于手动节点列表中。"
	case "EMPTY_INPUT":
		return "请提供至少一条节点链接。"
	}
	if reason, _, _ := diagnosticMessage(code); reason != "" {
		return reason
	}
	return "请输入有效的名称和单条节点链接。"
}

type manualCandidate struct {
	name   string
	record source.Record
	line   int
}

// parseManualBatch parses each physical line independently so one bad line is
// reported with its line number while the rest still succeed. Base64 input is
// decoded first and line numbers then refer to the decoded URI lines.
func parseManualBatch(text string) ([]manualCandidate, []ManualImportIssue) {
	lines := strings.Split(text, "\n")
	if decoded, ok := sourceinput.DecodeURIListBase64(strings.TrimSpace(text)); ok {
		lines = strings.Split(string(decoded), "\n")
	}
	var candidates []manualCandidate
	var issues []ManualImportIssue
	for i, raw := range lines {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		record, code := parseSingleURI(line)
		if code != "" {
			issues = append(issues, ManualImportIssue{Line: i + 1, Code: code, Message: manualParseMessage(code)})
			continue
		}
		name := strings.TrimSpace(record.Name)
		if name != "" && !validManualName(name) {
			issues = append(issues, ManualImportIssue{Line: i + 1, Code: "INVALID_INPUT", Message: manualParseMessage("INVALID_INPUT")})
			continue
		}
		candidates = append(candidates, manualCandidate{name: name, record: record, line: i + 1})
	}
	return candidates, issues
}

// normalizeManualInput rebuilds the URI-list snapshot. manual must mirror the
// edited source's existing flag: a regular static source stays non-manual so it
// keeps showing up as a proxy-group candidate.
func normalizeManualInput(records []source.Record, manual bool) storedSourceInput {
	raw := make([]string, 0, len(records))
	usable := false
	for i := range records {
		records[i].Index = i + 1
		if len(records[i].Raw) > 0 {
			raw = append(raw, string(records[i].Raw))
		}
		usable = usable || records[i].State == source.Complete
	}
	return storedSourceInput{
		Input:  source.Input{Raw: []byte(strings.Join(raw, "\n")), Format: "uri", Records: records, Usable: usable},
		Manual: manual,
	}
}

func manualRecord(name string, parsed source.Record) source.Record {
	parsed.Name = name
	parsed.Index = 0
	return parsed
}

// buildManualInput merges candidates into the current record list and drops
// exact duplicate connections. It returns the accepted candidates in the
// order they will appear, plus per-line duplicate issues.
func buildManualInput(existing storedSourceInput, graph source.Reconciliation, candidates []manualCandidate, position string, key []byte) (storedSourceInput, []manualCandidate, []ManualImportIssue) {
	known := make(map[string]bool)
	for _, definition := range graph.State.Definitions {
		if definition.Present {
			known[definition.Fingerprint] = true
		}
	}
	names := make(map[string]bool)
	for _, record := range existing.Input.Records {
		names[record.Name] = true
	}
	ordinal := len(existing.Input.Records)
	var accepted []manualCandidate
	var issues []ManualImportIssue
	for _, candidate := range candidates {
		name := candidate.name
		if name == "" {
			for {
				ordinal++
				name = fmt.Sprintf("手动节点 %d", ordinal)
				if !names[name] {
					break
				}
			}
		}
		fingerprint, err := source.ConnectionFingerprint(key, *candidate.record.Connection)
		if err != nil {
			issues = append(issues, ManualImportIssue{Line: candidate.line, Code: "INTERNAL_ERROR", Message: "无法计算连接参数。"})
			continue
		}
		if known[fingerprint] {
			issues = append(issues, ManualImportIssue{Line: candidate.line, Code: "DUPLICATE_DEFINITION", Message: manualParseMessage("DUPLICATE_DEFINITION")})
			continue
		}
		known[fingerprint] = true
		names[name] = true
		candidate.name = name
		candidate.record = manualRecord(name, candidate.record)
		accepted = append(accepted, candidate)
	}
	records := slices.Clone(existing.Input.Records)
	if position == "prepend" {
		prepended := make([]source.Record, 0, len(accepted)+len(records))
		for _, candidate := range accepted {
			prepended = append(prepended, candidate.record)
		}
		records = append(prepended, records...)
	} else {
		for _, candidate := range accepted {
			records = append(records, candidate.record)
		}
	}
	return normalizeManualInput(records, existing.Manual), accepted, issues
}

func acceptedIndexes(existingCount int, position string, accepted int) map[int]bool {
	result := make(map[int]bool, accepted)
	start := 1
	if position != "prepend" {
		start = existingCount + 1
	}
	for i := 0; i < accepted; i++ {
		result[start+i] = true
	}
	return result
}
