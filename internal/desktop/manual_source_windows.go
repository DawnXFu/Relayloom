package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/sqlite"
)

// Manual nodes live in one dedicated source with exactly one entry. The entry
// text is the ordered URI list shown by the dual-pane editor, so batch import,
// replace and reorder are single atomic commits against that entry.
const manualCollectionName = "手动节点"

type ManualDefinitionDraft struct {
	Name             string `json:"name"`
	URI              string `json:"uri"`
	DefinitionID     string `json:"definitionId,omitempty"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
	// SourceID selects the source being edited. Empty keeps the dedicated
	// manual collection used by older callers.
	SourceID string `json:"sourceId,omitempty"`
}

type DefinitionSummary struct {
	ID          string `json:"id"`
	NodeID      string `json:"nodeId"`
	SourceID    string `json:"sourceId"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Transport   string `json:"transport,omitempty"`
	TLS         bool   `json:"tls"`
	UDP         *bool  `json:"udp,omitempty"`
	Manual      bool   `json:"manual"`
	Revision    string `json:"revision"`
	RecordIndex int    `json:"recordIndex"`
}

type SourceNodeSummary struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Definitions []DefinitionSummary `json:"definitions"`
}

type SourceEntrySummary struct {
	ID     string      `json:"id"`
	Kind   string      `json:"kind"`
	Manual bool        `json:"manual"`
	Status EntryStatus `json:"status"`
}

// BatchManualDraft accepts plain multi-line URIs or a Base64-wrapped URI list.
// Position is "append" (default) or "prepend".
type BatchManualDraft struct {
	Text             string `json:"text"`
	Position         string `json:"position,omitempty"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
	SourceID         string `json:"sourceId,omitempty"`
}

type ManualReplaceDraft struct {
	Text             string `json:"text"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
	SourceID         string `json:"sourceId,omitempty"`
}

type ManualReorderDraft struct {
	DefinitionIDs    []string `json:"definitionIds"`
	ExpectedRevision string   `json:"expectedRevision,omitempty"`
	SourceID         string   `json:"sourceId,omitempty"`
}

type ManualImportIssue struct {
	Line    int    `json:"line"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ManualImportResult struct {
	SourceID  string              `json:"sourceId"`
	Revision  string              `json:"revision"`
	Added     []DefinitionSummary `json:"added"`
	Items     []DefinitionSummary `json:"items"`
	Issues    []ManualImportIssue `json:"issues"`
	NodeCount int                 `json:"nodeCount"`
}

type ManualDefinitionPage struct {
	SourceID string              `json:"sourceId"`
	Revision string              `json:"revision"`
	Items    []DefinitionSummary `json:"items"`
}

type pendingManualRemoval struct {
	token            string
	value            sqlite.SourceEntryImport
	expires          time.Time
	expectedRevision int64
}

// parseManual returns the stored input or the precise parse error code so the
// desktop binding can explain why a link was rejected instead of a generic
// "invalid input".
func parseManual(draft ManualDefinitionDraft) (storedSourceInput, string) {
	name := strings.TrimSpace(draft.Name)
	if !validManualName(name) || len(draft.URI) > 8192 {
		return storedSourceInput{}, "INVALID_INPUT"
	}
	input := sourceinput.Parse([]byte(draft.URI))
	if input.Format != "uri" || len(input.Records) != 1 || input.Records[0].State != source.Complete {
		code := input.Code
		if len(input.Records) == 1 && input.Records[0].Code != "" {
			code = input.Records[0].Code
		}
		if code == "" {
			code = "INVALID_INPUT"
		}
		return storedSourceInput{}, code
	}
	input.Records[0].Name = name
	return storedSourceInput{Input: input, Manual: true}, ""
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
		input := sourceinput.Parse([]byte(line))
		if input.Format != "uri" || len(input.Records) != 1 || input.Records[0].State != source.Complete {
			code := input.Code
			if len(input.Records) == 1 && input.Records[0].Code != "" {
				code = input.Records[0].Code
			}
			if code == "" {
				code = "INVALID_INPUT"
			}
			issues = append(issues, ManualImportIssue{Line: i + 1, Code: code, Message: manualParseMessage(code)})
			continue
		}
		record := input.Records[0]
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

func (s *SourceService) readManualCollection(ctx context.Context) (string, string, storedSourceInput, source.Reconciliation, bool) {
	w := s.workspace.workspace
	id, err := w.ManualSourceID(ctx)
	if err != nil {
		return "", "", storedSourceInput{}, source.Reconciliation{}, false
	}
	if exists, err := w.HasProxySource(ctx, id); err != nil || !exists {
		return "", "", storedSourceInput{}, source.Reconciliation{}, false
	}
	entries, err := w.SourceEntries(ctx, id, false)
	if err != nil || len(entries) != 1 {
		return "", "", storedSourceInput{}, source.Reconciliation{}, false
	}
	input, err := s.savedEntry(ctx, entries[0].ID)
	if err != nil || !input.Manual {
		return "", "", storedSourceInput{}, source.Reconciliation{}, false
	}
	graph, err := s.readGraph(ctx, id)
	if err != nil {
		return "", "", storedSourceInput{}, source.Reconciliation{}, false
	}
	return id, entries[0].ID, input, graph, true
}

// readEditableSource resolves a source whose single entry is an ordered URI
// list, so node operations can target any static text/file source in place.
// An empty sourceID keeps using the dedicated manual collection. Remote URL
// subscriptions are rejected: their nodes come from the remote document.
func (s *SourceService) readEditableSource(ctx context.Context, sourceID string) (string, string, storedSourceInput, source.Reconciliation, string) {
	if sourceID == "" {
		id, entryID, input, graph, ok := s.readManualCollection(ctx)
		if !ok {
			return "", "", storedSourceInput{}, source.Reconciliation{}, "NOT_FOUND"
		}
		return id, entryID, input, graph, ""
	}
	if !validUUID(sourceID) {
		return "", "", storedSourceInput{}, source.Reconciliation{}, "INVALID_INPUT"
	}
	w := s.workspace.workspace
	if exists, err := w.HasProxySource(ctx, sourceID); err != nil || !exists {
		return "", "", storedSourceInput{}, source.Reconciliation{}, "NOT_FOUND"
	}
	entries, err := w.SourceEntries(ctx, sourceID, false)
	if err != nil || len(entries) != 1 {
		return "", "", storedSourceInput{}, source.Reconciliation{}, "NOT_FOUND"
	}
	if entries[0].Kind == "url" {
		return "", "", storedSourceInput{}, source.Reconciliation{}, "REMOTE_SOURCE"
	}
	input, err := s.savedEntry(ctx, entries[0].ID)
	if err != nil {
		return "", "", storedSourceInput{}, source.Reconciliation{}, "SOURCE_READ_FAILED"
	}
	if input.Profile != nil {
		return "", "", storedSourceInput{}, source.Reconciliation{}, "REMOTE_SOURCE"
	}
	if input.Input.Format != "uri" {
		return "", "", storedSourceInput{}, source.Reconciliation{}, "NOT_URI_LIST"
	}
	graph, err := s.readGraph(ctx, sourceID)
	if err != nil {
		return "", "", storedSourceInput{}, source.Reconciliation{}, "SOURCE_READ_FAILED"
	}
	return sourceID, entries[0].ID, input, graph, ""
}

// editableCollection applies the create-on-first-use behaviour only to the
// legacy no-sourceID manual editor; an explicit source must already exist.
func (s *SourceService) editableCollection(ctx context.Context, sourceID string, create bool) (string, string, storedSourceInput, source.Reconciliation, string, error) {
	if sourceID == "" && create {
		id, entryID, input, graph, err := s.ensureManualCollection(ctx)
		if err != nil {
			return "", "", storedSourceInput{}, source.Reconciliation{}, "", err
		}
		return id, entryID, input, graph, "", nil
	}
	id, entryID, input, graph, code := s.readEditableSource(ctx, sourceID)
	return id, entryID, input, graph, code, nil
}

func editableSourceProblem[T any](code string) Result[T] {
	switch code {
	case "REMOTE_SOURCE":
		return problem[T]("INVALID_INPUT", "远程订阅来源的节点由订阅地址决定，不能在原地编辑。")
	case "NOT_URI_LIST":
		return problem[T]("INVALID_INPUT", "该来源的节点不是可编辑的 URI 列表。")
	case "NOT_FOUND":
		return problem[T]("NOT_FOUND", "找不到可编辑的来源。")
	case "SOURCE_READ_FAILED":
		return problem[T]("SOURCE_READ_FAILED", "无法读取可编辑的来源。")
	default:
		return problem[T]("INVALID_INPUT", "来源标识无效。")
	}
}

// ensureManualCollection returns the dedicated manual source, creating it with
// one empty entry on first use. The caller holds the workspace lock.
func (s *SourceService) ensureManualCollection(ctx context.Context) (string, string, storedSourceInput, source.Reconciliation, error) {
	if sourceID, entryID, input, graph, ok := s.readManualCollection(ctx); ok {
		return sourceID, entryID, input, graph, nil
	}
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return "", "", storedSourceInput{}, source.Reconciliation{}, err
	}
	sourceID, sourceErr := uuid.NewRandom()
	entryID, entryErr := uuid.NewRandom()
	if errors.Join(sourceErr, entryErr) != nil {
		return "", "", storedSourceInput{}, source.Reconciliation{}, errors.New("allocate manual source")
	}
	input := storedSourceInput{Input: source.Input{Format: "uri"}, Manual: true}
	payload, err := json.Marshal(input)
	if err != nil {
		return "", "", storedSourceInput{}, source.Reconciliation{}, err
	}
	defer clear(payload)
	graphBytes, reconciled, err := s.sourceGraph(ctx, sourceID.String(), entryID.String(), payload)
	if err != nil {
		return "", "", storedSourceInput{}, source.Reconciliation{}, err
	}
	_, err = w.CommitSourceInput(ctx, sqlite.SourceEntryImport{
		SourceID: sourceID.String(), EntryID: entryID.String(), Name: manualCollectionName, Kind: "text",
		Payload: payload, Revision: settings.Revision, Graph: graphBytes, Identity: reconciled.State, Manual: true,
	})
	if err != nil {
		return "", "", storedSourceInput{}, source.Reconciliation{}, err
	}
	return sourceID.String(), entryID.String(), input, reconciled, nil
}

// commitManualInput writes one reconciled manual entry snapshot and returns the
// new revision and graph.
func (s *SourceService) commitManualInput(ctx context.Context, sourceID, entryID string, next storedSourceInput, expected int64) (int64, source.Reconciliation, error) {
	payload, err := json.Marshal(next)
	if err != nil {
		return 0, source.Reconciliation{}, err
	}
	defer clear(payload)
	graphBytes, reconciled, err := s.sourceGraph(ctx, sourceID, entryID, payload)
	if err != nil {
		return 0, source.Reconciliation{}, err
	}
	seq, err := s.workspace.workspace.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: sourceID, EntryID: entryID, Payload: payload, Graph: graphBytes,
		Identity: reconciled.State, ExpectedRevision: expected,
	})
	if err != nil {
		return 0, source.Reconciliation{}, err
	}
	return seq, reconciled, nil
}

func manualDefinitionItems(sourceID, entryID string, input storedSourceInput, graph source.Reconciliation, revision string) []DefinitionSummary {
	links := make(map[int]source.ObservationLink)
	for _, link := range graph.Links {
		if link.EntryID == entryID {
			links[link.Index] = link
		}
	}
	items := make([]DefinitionSummary, 0, len(input.Input.Records))
	for _, record := range input.Input.Records {
		link, ok := links[record.Index]
		if !ok || link.DefinitionID == "" {
			continue
		}
		items = append(items, definitionSummary(link, sourceID, input, revision))
	}
	return items
}

func manualNodeCount(graph source.Reconciliation) int {
	count := 0
	for _, node := range graph.State.Nodes {
		if node.Present {
			count++
		}
	}
	return count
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

func (s *SourceService) CreateManualDefinition(ctx context.Context, draft ManualDefinitionDraft) Result[DefinitionSummary] {
	input, code := parseManual(draft)
	if code != "" || draft.DefinitionID != "" || draft.ExpectedRevision != "" {
		if code == "" {
			code = "INVALID_INPUT"
		}
		return problem[DefinitionSummary](code, manualParseMessage(code))
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	sourceID, entryID, existing, graph, err := s.ensureManualCollection(ctx)
	if err != nil {
		return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法准备自建节点。")
	}
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problem[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区密钥。")
	}
	defer clear(key)
	candidate := manualCandidate{name: input.Input.Records[0].Name, record: input.Input.Records[0]}
	next, accepted, issues := buildManualInput(existing, graph, []manualCandidate{candidate}, "append", key)
	if len(accepted) == 0 {
		code := "INVALID_INPUT"
		message := manualParseMessage(code)
		if len(issues) > 0 {
			code, message = issues[0].Code, issues[0].Message
		}
		return problem[DefinitionSummary](code, message)
	}
	seq, reconciled, err := s.commitManualInput(ctx, sourceID, entryID, next, settings.Revision)
	if err != nil {
		return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法保存自建节点。")
	}
	if s.workspace.autoDetection != nil {
		s.workspace.autoDetection(ctx, sourceID, sourceIdentityDelta{prior: graph.State, next: reconciled.State})
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(sourceID, revision)
	index := len(existing.Input.Records) + 1
	for _, link := range reconciled.Links {
		if link.EntryID == entryID && link.Index == index {
			return success(definitionSummary(link, sourceID, next, revision))
		}
	}
	return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法计算节点关联。")
}

func (s *SourceService) BatchImportManualDefinitions(ctx context.Context, draft BatchManualDraft) Result[ManualImportResult] {
	position := draft.Position
	if position == "" {
		position = "append"
	}
	if position != "append" && position != "prepend" {
		return problem[ManualImportResult]("INVALID_INPUT", "请选择追加或前置。")
	}
	if len(draft.Text) > sourceinput.MaxInputBytes {
		return problem[ManualImportResult]("INPUT_LIMIT", "输入超过 8 MiB。")
	}
	candidates, issues := parseManualBatch(draft.Text)
	if len(candidates) == 0 {
		if len(issues) == 0 {
			issues = append(issues, ManualImportIssue{Code: "EMPTY_INPUT", Message: manualParseMessage("EMPTY_INPUT")})
		}
		return success(ManualImportResult{Items: []DefinitionSummary{}, Added: []DefinitionSummary{}, Issues: issues})
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[ManualImportResult]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	if draft.ExpectedRevision != "" && draft.ExpectedRevision != strconv.FormatInt(settings.Revision, 10) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(settings.Revision, 10))
	}
	sourceID, entryID, existing, graph, code, err := s.editableCollection(ctx, draft.SourceID, true)
	if err != nil {
		return problem[ManualImportResult]("SOURCE_SAVE_FAILED", "无法准备可编辑来源。")
	}
	if code != "" {
		return editableSourceProblem[ManualImportResult](code)
	}
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problem[ManualImportResult]("WORKSPACE_UNAVAILABLE", "无法读取工作区密钥。")
	}
	defer clear(key)
	next, accepted, mergeIssues := buildManualInput(existing, graph, candidates, position, key)
	issues = append(issues, mergeIssues...)
	if len(accepted) == 0 {
		revision := strconv.FormatInt(settings.Revision, 10)
		return success(ManualImportResult{
			SourceID: sourceID, Revision: revision, Added: []DefinitionSummary{},
			Items: manualDefinitionItems(sourceID, entryID, existing, graph, revision), Issues: issues,
			NodeCount: manualNodeCount(graph),
		})
	}
	seq, reconciled, err := s.commitManualInput(ctx, sourceID, entryID, next, settings.Revision)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, sqlite.ErrRevisionConflict) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(settings.Revision, 10))
	}
	if err != nil {
		return problem[ManualImportResult]("SOURCE_SAVE_FAILED", "无法保存自建节点。")
	}
	if s.workspace.autoDetection != nil {
		s.workspace.autoDetection(ctx, sourceID, sourceIdentityDelta{prior: graph.State, next: reconciled.State})
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(sourceID, revision)
	items := manualDefinitionItems(sourceID, entryID, next, reconciled, revision)
	wanted := acceptedIndexes(len(existing.Input.Records), position, len(accepted))
	added := make([]DefinitionSummary, 0, len(accepted))
	for _, item := range items {
		if wanted[item.RecordIndex] {
			added = append(added, item)
		}
	}
	return success(ManualImportResult{
		SourceID: sourceID, Revision: revision, Added: added, Items: items, Issues: issues,
		NodeCount: manualNodeCount(reconciled),
	})
}

func (s *SourceService) ReplaceManualDefinitions(ctx context.Context, draft ManualReplaceDraft) Result[ManualImportResult] {
	if len(draft.Text) > sourceinput.MaxInputBytes {
		return problem[ManualImportResult]("INPUT_LIMIT", "输入超过 8 MiB。")
	}
	candidates, issues := parseManualBatch(draft.Text)
	if len(candidates) == 0 {
		if len(issues) == 0 {
			issues = append(issues, ManualImportIssue{Code: "EMPTY_INPUT", Message: manualParseMessage("EMPTY_INPUT")})
		}
		return success(ManualImportResult{Items: []DefinitionSummary{}, Added: []DefinitionSummary{}, Issues: issues})
	}
	if len(issues) > 0 {
		// Save is all-or-nothing: report every bad line without touching the
		// existing list.
		return success(ManualImportResult{Items: []DefinitionSummary{}, Added: []DefinitionSummary{}, Issues: issues})
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[ManualImportResult]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	if draft.ExpectedRevision != "" && draft.ExpectedRevision != strconv.FormatInt(settings.Revision, 10) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(settings.Revision, 10))
	}
	sourceID, entryID, existing, graph, code, err := s.editableCollection(ctx, draft.SourceID, true)
	if err != nil {
		return problem[ManualImportResult]("SOURCE_SAVE_FAILED", "无法准备可编辑来源。")
	}
	if code != "" {
		return editableSourceProblem[ManualImportResult](code)
	}
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problem[ManualImportResult]("WORKSPACE_UNAVAILABLE", "无法读取工作区密钥。")
	}
	defer clear(key)
	next, accepted, mergeIssues := buildManualInput(storedSourceInput{Manual: existing.Manual}, source.Reconciliation{}, candidates, "append", key)
	issues = append(issues, mergeIssues...)
	if len(accepted) == 0 {
		revision := strconv.FormatInt(settings.Revision, 10)
		return success(ManualImportResult{
			SourceID: sourceID, Revision: revision, Added: []DefinitionSummary{},
			Items: manualDefinitionItems(sourceID, entryID, existing, graph, revision), Issues: issues,
			NodeCount: manualNodeCount(graph),
		})
	}
	priorDefinitions := make(map[string]bool)
	for _, definition := range graph.State.Definitions {
		if definition.Present {
			priorDefinitions[definition.ID] = true
		}
	}
	seq, reconciled, err := s.commitManualInput(ctx, sourceID, entryID, next, settings.Revision)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, sqlite.ErrRevisionConflict) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(settings.Revision, 10))
	}
	if err != nil {
		return problem[ManualImportResult]("SOURCE_SAVE_FAILED", "无法保存自建节点。")
	}
	if s.workspace.autoDetection != nil {
		s.workspace.autoDetection(ctx, sourceID, sourceIdentityDelta{prior: graph.State, next: reconciled.State})
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(sourceID, revision)
	items := manualDefinitionItems(sourceID, entryID, next, reconciled, revision)
	added := make([]DefinitionSummary, 0)
	for _, item := range items {
		if !priorDefinitions[item.ID] {
			added = append(added, item)
		}
	}
	return success(ManualImportResult{
		SourceID: sourceID, Revision: revision, Added: added, Items: items, Issues: issues,
		NodeCount: manualNodeCount(reconciled),
	})
}

func (s *SourceService) ReorderManualDefinitions(ctx context.Context, draft ManualReorderDraft) Result[ManualImportResult] {
	if len(draft.DefinitionIDs) == 0 {
		return problem[ManualImportResult]("INVALID_INPUT", "请提供要排序的连接。")
	}
	seen := make(map[string]bool)
	for _, id := range draft.DefinitionIDs {
		if !validUUID(id) || seen[id] {
			return problem[ManualImportResult]("INVALID_INPUT", "连接标识无效或重复。")
		}
		seen[id] = true
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[ManualImportResult]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	if draft.ExpectedRevision != "" && draft.ExpectedRevision != strconv.FormatInt(settings.Revision, 10) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(settings.Revision, 10))
	}
	sourceID, entryID, existing, graph, code := s.readEditableSource(ctx, draft.SourceID)
	if code != "" {
		return editableSourceProblem[ManualImportResult](code)
	}
	byDefinition := make(map[string]int)
	for _, link := range graph.Links {
		if link.DefinitionID != "" {
			if _, found := byDefinition[link.DefinitionID]; !found {
				byDefinition[link.DefinitionID] = link.Index
			}
		}
	}
	order := make([]int, 0, len(existing.Input.Records))
	used := make(map[int]bool)
	for _, id := range draft.DefinitionIDs {
		index, found := byDefinition[id]
		if !found || index <= 0 || index > len(existing.Input.Records) {
			return problem[ManualImportResult]("NOT_FOUND", "找不到要排序的连接。")
		}
		order = append(order, index)
		used[index] = true
	}
	for index := 1; index <= len(existing.Input.Records); index++ {
		if !used[index] {
			order = append(order, index)
		}
	}
	records := make([]source.Record, 0, len(order))
	for _, index := range order {
		records = append(records, existing.Input.Records[index-1])
	}
	next := normalizeManualInput(records, existing.Manual)
	seq, reconciled, err := s.commitManualInput(ctx, sourceID, entryID, next, settings.Revision)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, sqlite.ErrRevisionConflict) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(settings.Revision, 10))
	}
	if err != nil {
		return problem[ManualImportResult]("SOURCE_SAVE_FAILED", "无法保存节点顺序。")
	}
	if s.workspace.autoDetection != nil {
		s.workspace.autoDetection(ctx, sourceID, sourceIdentityDelta{prior: graph.State, next: reconciled.State})
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(sourceID, revision)
	return success(ManualImportResult{
		SourceID: sourceID, Revision: revision, Added: []DefinitionSummary{},
		Items: manualDefinitionItems(sourceID, entryID, next, reconciled, revision), Issues: []ManualImportIssue{},
		NodeCount: manualNodeCount(reconciled),
	})
}

func (s *SourceService) ListManualDefinitions(ctx context.Context) Result[ManualDefinitionPage] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[ManualDefinitionPage]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	revision := strconv.FormatInt(settings.Revision, 10)
	sourceID, entryID, input, graph, ok := s.readManualCollection(ctx)
	if !ok {
		return success(ManualDefinitionPage{Revision: revision, Items: []DefinitionSummary{}})
	}
	return success(ManualDefinitionPage{SourceID: sourceID, Revision: revision, Items: manualDefinitionItems(sourceID, entryID, input, graph, revision)})
}

func (s *SourceService) ListEditableDefinitions(ctx context.Context, request SourceRequest) Result[ManualDefinitionPage] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[ManualDefinitionPage]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	revision := strconv.FormatInt(settings.Revision, 10)
	sourceID, entryID, input, graph, code := s.readEditableSource(ctx, request.SourceID)
	if code == "NOT_FOUND" {
		return success(ManualDefinitionPage{Revision: revision, Items: []DefinitionSummary{}})
	}
	if code != "" {
		return editableSourceProblem[ManualDefinitionPage](code)
	}
	return success(ManualDefinitionPage{SourceID: sourceID, Revision: revision, Items: manualDefinitionItems(sourceID, entryID, input, graph, revision)})
}

func (s *SourceService) UpdateManualDefinition(ctx context.Context, draft ManualDefinitionDraft) Result[DefinitionSummary] {
	name := strings.TrimSpace(draft.Name)
	if !validManualName(name) || !validUUID(draft.DefinitionID) {
		return problem[DefinitionSummary]("INVALID_INPUT", manualParseMessage("INVALID_INPUT"))
	}
	// An empty URI renames the node only and keeps its connection parameters.
	uri := strings.TrimSpace(draft.URI)
	var parsed storedSourceInput
	if uri != "" {
		var parseCode string
		parsed, parseCode = parseManual(ManualDefinitionDraft{Name: name, URI: draft.URI})
		if parseCode != "" {
			return problem[DefinitionSummary](parseCode, manualParseMessage(parseCode))
		}
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	sourceID, entryID, existing, graph, code := s.readEditableSource(ctx, draft.SourceID)
	if code != "" {
		return editableSourceProblem[DefinitionSummary](code)
	}
	settings, err := w.Settings(ctx)
	if err != nil || strconv.FormatInt(settings.Revision, 10) != draft.ExpectedRevision {
		return problem[DefinitionSummary]("REVISION_CONFLICT", "工作区已更新，请重新读取。")
	}
	linkIndex := -1
	for i, link := range graph.Links {
		if link.DefinitionID == draft.DefinitionID {
			linkIndex = i
			break
		}
	}
	if linkIndex < 0 || graph.Links[linkIndex].Index <= 0 || graph.Links[linkIndex].Index > len(existing.Input.Records) {
		return problem[DefinitionSummary]("NOT_FOUND", "找不到可编辑的连接。")
	}
	link := graph.Links[linkIndex]
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problem[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区密钥。")
	}
	defer clear(key)
	oldRow := existing.Input.Records[link.Index-1]
	if oldRow.Connection == nil {
		return problem[DefinitionSummary]("NOT_FOUND", "找不到可编辑的连接。")
	}
	row := oldRow
	fingerprint, err := source.ConnectionFingerprint(key, *oldRow.Connection)
	if err != nil {
		return problem[DefinitionSummary]("INTERNAL_ERROR", "无法计算连接参数。")
	}
	if uri != "" {
		row = parsed.Input.Records[0]
		fingerprint, err = source.ConnectionFingerprint(key, *row.Connection)
		if err != nil {
			return problem[DefinitionSummary]("INTERNAL_ERROR", "无法计算连接参数。")
		}
		for _, definition := range graph.State.Definitions {
			if definition.Present && definition.ID != draft.DefinitionID && definition.Fingerprint == fingerprint {
				return problem[DefinitionSummary]("DUPLICATE_DEFINITION", manualParseMessage("DUPLICATE_DEFINITION"))
			}
		}
	}
	prior := graph.State
	prior.Nodes = slices.Clone(prior.Nodes)
	prior.Definitions = slices.Clone(prior.Definitions)
	for i := range prior.Nodes {
		prior.Nodes[i].Names = slices.Clone(prior.Nodes[i].Names)
	}
	for i, definition := range graph.State.Definitions {
		if definition.ID == draft.DefinitionID {
			graph.State.Definitions[i].Fingerprint = fingerprint
		}
	}
	for i, node := range graph.State.Nodes {
		if node.ID != link.NodeID {
			continue
		}
		names := make([]string, 0, len(node.Names))
		for _, existingName := range node.Names {
			if existingName != link.Name && existingName != oldRow.Name && !slices.Contains(names, existingName) {
				names = append(names, existingName)
			}
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
		graph.State.Nodes[i].Names = names
	}
	graph.Links[linkIndex].Name, graph.Links[linkIndex].Fingerprint = name, fingerprint
	records := slices.Clone(existing.Input.Records)
	records[link.Index-1] = manualRecord(name, row)
	next := normalizeManualInput(records, existing.Manual)
	payload, err := json.Marshal(next)
	if err != nil {
		return problem[DefinitionSummary]("INTERNAL_ERROR", "无法编码自建连接。")
	}
	defer clear(payload)
	graphBytes, err := json.Marshal(graph)
	if err != nil {
		return problem[DefinitionSummary]("INTERNAL_ERROR", "无法编码自建连接。")
	}
	defer clear(graphBytes)
	seq, err := w.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: sourceID, EntryID: entryID, Payload: payload, Graph: graphBytes, Identity: graph.State,
		ExpectedRevision: settings.Revision,
	})
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, sqlite.ErrRevisionConflict) {
		return problem[DefinitionSummary]("REVISION_CONFLICT", "工作区已更新，请重新读取。")
	}
	if err != nil {
		return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法保存自建连接。")
	}
	if s.workspace.autoDetection != nil {
		s.workspace.autoDetection(ctx, sourceID, sourceIdentityDelta{prior: prior, next: graph.State})
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(sourceID, revision)
	return success(definitionSummary(graph.Links[linkIndex], sourceID, next, revision))
}

func (s *SourceService) PreviewDeleteManualDefinition(ctx context.Context, request SourceImpactRequest) Result[EntryRemovalPreview] {
	if !validUUID(request.ID) {
		return problem[EntryRemovalPreview]("INVALID_INPUT", "连接标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	sourceID, entryID, existing, graph, code := s.readEditableSource(ctx, request.SourceID)
	if code != "" {
		return editableSourceProblem[EntryRemovalPreview](code)
	}
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[EntryRemovalPreview]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	if request.ExpectedRevision != strconv.FormatInt(settings.Revision, 10) {
		return sourceRevisionConflict[EntryRemovalPreview](strconv.FormatInt(settings.Revision, 10))
	}
	removeIndex := 0
	for _, link := range graph.Links {
		if link.DefinitionID == request.ID {
			removeIndex = link.Index
			break
		}
	}
	if removeIndex <= 0 || removeIndex > len(existing.Input.Records) {
		return problem[EntryRemovalPreview]("NOT_FOUND", "找不到自建连接。")
	}
	records := make([]source.Record, 0, len(existing.Input.Records)-1)
	records = append(records, existing.Input.Records[:removeIndex-1]...)
	records = append(records, existing.Input.Records[removeIndex:]...)
	next := normalizeManualInput(records, existing.Manual)
	payload, err := json.Marshal(next)
	if err != nil {
		return problem[EntryRemovalPreview]("INTERNAL_ERROR", "无法计算移除影响。")
	}
	graphBytes, result, err := s.sourceGraph(ctx, sourceID, entryID, payload)
	if err != nil {
		return problem[EntryRemovalPreview]("INTERNAL_ERROR", "无法计算移除影响。")
	}
	roots := removedIdentities(graph.State, result.State)
	impact, err := s.workspace.deletionImpact(ctx, roots...)
	if err != nil {
		return problem[EntryRemovalPreview]("SOURCE_READ_FAILED", "无法读取连接引用。")
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problem[EntryRemovalPreview]("INTERNAL_ERROR", "无法生成移除确认。")
	}
	s.manualRemoval = &pendingManualRemoval{
		token: token.String(), expires: time.Now().Add(5 * time.Minute), expectedRevision: settings.Revision,
		value: sqlite.SourceEntryImport{SourceID: sourceID, EntryID: entryID, Payload: payload, Graph: graphBytes, Identity: result.State},
	}
	return success(EntryRemovalPreview{Token: s.manualRemoval.token, MissingNodes: result.Removed, Dependents: impact.Dependents})
}

func removedIdentities(prior, next source.IdentityState) []string {
	present := make(map[string]bool)
	for _, node := range next.Nodes {
		if node.Present {
			present[node.ID] = true
		}
	}
	for _, definition := range next.Definitions {
		if definition.Present {
			present[definition.ID] = true
		}
	}
	var roots []string
	for _, node := range prior.Nodes {
		if node.Present && !present[node.ID] {
			roots = append(roots, node.ID)
		}
	}
	for _, definition := range prior.Definitions {
		if definition.Present && !present[definition.ID] {
			roots = append(roots, definition.ID)
		}
	}
	return roots
}

func (s *SourceService) DeleteManualDefinition(ctx context.Context, confirmation GroupConfirmation) Result[ImportedSourceChange] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.manualRemoval
	if pending == nil || pending.token != confirmation.Token {
		return problem[ImportedSourceChange]("CONFIRMATION_REQUIRED", "请重新预览移除影响。")
	}
	s.manualRemoval = nil
	if !time.Now().Before(pending.expires) {
		return problem[ImportedSourceChange]("STALE_CONFIRMATION", "移除确认已过期，请重新预览。")
	}
	value := pending.value
	seq, err := s.workspace.workspace.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: value.SourceID, EntryID: value.EntryID, Payload: value.Payload, Graph: value.Graph,
		Identity: value.Identity, ExpectedRevision: pending.expectedRevision,
	})
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, sqlite.ErrRevisionConflict) {
		return problem[ImportedSourceChange]("STALE_CONFIRMATION", "工作区已更新，请重新预览。")
	}
	if err != nil {
		return problem[ImportedSourceChange]("SOURCE_SAVE_FAILED", "无法移除入口。")
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(value.SourceID, revision)
	return success(ImportedSourceChange{SourceID: value.SourceID, EntryID: value.EntryID, ChangeSeq: revision})
}

func definitionSummary(link source.ObservationLink, owner string, input storedSourceInput, revision string) DefinitionSummary {
	view := DefinitionSummary{
		ID: link.DefinitionID, NodeID: link.NodeID, SourceID: owner, Name: link.Name,
		Manual: input.Manual, Revision: revision, RecordIndex: link.Index,
	}
	if link.Index > 0 && link.Index <= len(input.Input.Records) {
		if row := input.Input.Records[link.Index-1]; row.Connection != nil {
			view.Protocol, view.Transport, view.TLS = row.Connection.Protocol, row.Connection.Transport.Kind, row.Connection.TLS != nil
			view.UDP = row.Connection.UDP
		}
	}
	return view
}

func (s *SourceService) ListEntries(ctx context.Context, request SourceRequest) Result[[]SourceEntrySummary] {
	if !validUUID(request.SourceID) {
		return problem[[]SourceEntrySummary]("INVALID_INPUT", "来源标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	list, err := w.SourceEntries(ctx, request.SourceID, false)
	if err != nil {
		return problem[[]SourceEntrySummary]("SOURCE_READ_FAILED", "无法读取来源入口。")
	}
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[[]SourceEntrySummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	rows := make([]SourceEntrySummary, 0, len(list))
	for _, entry := range list {
		input, err := s.savedEntry(ctx, entry.ID)
		if err != nil {
			return problem[[]SourceEntrySummary]("SOURCE_READ_FAILED", "无法读取来源入口。")
		}
		status := input.Refresh
		if input.Profile == nil {
			status.State = "static"
		}
		rows = append(rows, SourceEntrySummary{ID: entry.ID, Kind: entry.Kind, Manual: input.Manual,
			Status: EntryStatus{Revision: strconv.FormatInt(settings.Revision, 10), Refresh: status}})
	}
	return success(rows)
}

func (s *SourceService) ListNodes(ctx context.Context, request SourceRequest) Result[[]SourceNodeSummary] {
	if !validUUID(request.SourceID) {
		return problem[[]SourceNodeSummary]("INVALID_INPUT", "来源标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	nodes, err := s.listNodes(ctx, request.SourceID)
	if err != nil {
		return problem[[]SourceNodeSummary]("SOURCE_READ_FAILED", "无法读取逻辑节点。")
	}
	return success(nodes)
}

func (s *SourceService) GetNode(ctx context.Context, request GroupRequest) Result[SourceNodeSummary] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[SourceNodeSummary]("SOURCE_READ_FAILED", "无法读取逻辑节点。")
	}
	nodes, err := s.listNodes(ctx, graph.Identities[request.ID].Owner)
	if err == nil {
		for _, node := range nodes {
			if node.ID == request.ID {
				return success(node)
			}
		}
	}
	return problem[SourceNodeSummary]("NOT_FOUND", "找不到逻辑节点。")
}

func (s *SourceService) getDefinition(ctx context.Context, request GroupRequest) Result[DefinitionSummary] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[DefinitionSummary]("SOURCE_READ_FAILED", "无法读取连接定义。")
	}
	nodes, err := s.listNodes(ctx, graph.Identities[graph.Identities[request.ID].Owner].Owner)
	if err == nil {
		for _, node := range nodes {
			for _, definition := range node.Definitions {
				if definition.ID == request.ID {
					return success(definition)
				}
			}
		}
	}
	return problem[DefinitionSummary]("NOT_FOUND", "找不到连接定义。")
}

func (s *SourceService) listNodes(ctx context.Context, owner string) ([]SourceNodeSummary, error) {
	graph, err := s.readGraph(ctx, owner)
	if err != nil {
		return nil, err
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return nil, err
	}
	revision := strconv.FormatInt(settings.Revision, 10)
	rows := []SourceNodeSummary{}
	index := make(map[string]int)
	seen := make(map[string]bool)
	inputs := make(map[string]storedSourceInput)
	for _, link := range graph.Links {
		if link.DefinitionID == "" || seen[link.DefinitionID] {
			continue
		}
		input, ok := inputs[link.EntryID]
		if !ok {
			input, err = s.savedEntry(ctx, link.EntryID)
			if err != nil {
				return nil, err
			}
			inputs[link.EntryID] = input
		}
		if link.Index <= 0 || link.Index > len(input.Input.Records) {
			continue
		}
		i, ok := index[link.NodeID]
		if !ok {
			i = len(rows)
			index[link.NodeID] = i
			name := link.Name
			if name == "" {
				name = "未命名节点"
			}
			rows = append(rows, SourceNodeSummary{ID: link.NodeID, Name: name})
		}
		rows[i].Definitions = append(rows[i].Definitions, definitionSummary(link, owner, input, revision))
		seen[link.DefinitionID] = true
	}
	return rows, nil
}
