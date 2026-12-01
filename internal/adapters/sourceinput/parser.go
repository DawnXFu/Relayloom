package sourceinput

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"relayloom/internal/domain/source"
)

const (
	MaxInputBytes = 8 << 20
	maxRecords    = 10000
)

func Parse(raw []byte) source.Input {
	if len(raw) > MaxInputBytes {
		return source.Input{Code: "INPUT_LIMIT"}
	}
	result := source.Input{Raw: bytes.Clone(raw)}
	text := bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}))
	if len(text) == 0 {
		result.Code = "EMPTY_INPUT"
		return result
	}
	if !utf8.Valid(text) {
		result.Code = "INVALID_ENCODING"
		return result
	}
	switch {
	case text[0] == '<':
		result.Code = "NON_SUBSCRIPTION_PAGE"
		return result
	case text[0] == '{' || text[0] == '[':
		result.Format, result.Records, result.Code = parseJSON(text)
	case isURIText(text):
		result.Format, result.Records, result.Code = "uri", parseURILines(text), ""
	default:
		if decoded, ok := decodeBase64(string(text), true); ok && utf8.Valid(decoded) && isURIText(decoded) {
			result.Format, result.Records = "base64", parseURILines(decoded)
		} else {
			result.Format, result.Records, result.Code = parseYAML(text)
		}
	}
	if len(result.Records) > maxRecords {
		return source.Input{Raw: result.Raw, Format: result.Format, Code: "RECORD_LIMIT"}
	}
	for i := range result.Records {
		result.Records[i].Index = i + 1
		result.Usable = result.Usable || result.Records[i].State == source.Complete
	}
	if result.Code == "" && !result.Usable {
		result.Code = "NO_COMPLETE_RECORDS"
	}
	return result
}

func isURIText(text []byte) bool {
	// Only the first meaningful line decides. Scanning the whole file let a
	// `tls://` address inside a Clash YAML document turn it into "URI text".
	for line := range strings.Lines(string(text)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		scheme, _, found := strings.Cut(line, "://")
		if !found || scheme == "" || scheme == "http" || scheme == "https" {
			return false
		}
		for _, c := range scheme {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '.' || c == '-') {
				return false
			}
		}
		return true
	}
	return false
}

func parseURILines(text []byte) []source.Record {
	var records []source.Record
	for line := range strings.Lines(string(text)) {
		value := strings.TrimSpace(line)
		if value != "" {
			record := parseURI(value)
			record.Raw = []byte(strings.TrimRight(line, "\r\n"))
			records = append(records, record)
		}
		if len(records) > maxRecords {
			break
		}
	}
	return records
}

// DecodeURIListBase64 reports whether the whole text is a Base64 body whose
// decoded content is a URI list. Manual node editors accept both plain
// multi-line URIs and Base64-wrapped lists, so line-level diagnostics need the
// decoded text rather than the encoded original.
func DecodeURIListBase64(text string) ([]byte, bool) {
	decoded, ok := decodeBase64(text, true)
	if !ok || !utf8.Valid(decoded) || !isURIText(decoded) {
		return nil, false
	}
	return decoded, true
}

func decodeBase64(input string, whitespace bool) ([]byte, bool) {
	if whitespace {
		input = strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
				return -1
			}
			return r
		}, input)
	}
	for _, encoding := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if decoded, err := encoding.Strict().DecodeString(input); err == nil {
			return decoded, true
		}
	}
	return nil, false
}

func failed(state source.ParseState, code string) source.Record {
	return source.Record{State: state, Code: code}
}

func invalid(code string) source.Record { return failed(source.Invalid, code) }

func unsupported(code string) source.Record { return failed(source.Unsupported, code) }

func safeName(value string) bool {
	return len(value) <= 512 && !strings.ContainsFunc(value, unicode.IsControl)
}

func validateConnection(connection source.Connection, name string) source.Record {
	if !safeName(name) || connection.Server == "" || connection.Port == 0 ||
		connection.Credential == "" || !utf8.ValidString(connection.Credential) ||
		strings.ContainsFunc(connection.Credential, unicode.IsControl) {
		return invalid("INVALID_CONNECTION")
	}
	return source.Record{State: source.Complete, Name: name, Connection: &connection}
}

func nonNode(count int) source.Record {
	return source.Record{State: source.NonNode, Code: "NON_NODE_CONTENT", Raw: []byte(fmt.Sprintf("%d non-node section(s)", count))}
}
