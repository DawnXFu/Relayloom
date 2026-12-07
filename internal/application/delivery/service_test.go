package delivery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"relayloom/internal/application/generation"
)

const (
	testTarget = "11111111-1111-4111-8111-111111111111"
	testOther  = "22222222-2222-4222-8222-222222222222"
	testConfig = "Synthetic config"
)

// fakeStore is an in-memory workspace that keeps the published state, the
// credential and the digest lookup the real repository keeps, so a test drives
// the same sequence an export and a subscription go through.
type fakeStore struct {
	formats  map[string]string
	names    map[string]string
	states   map[string]generation.State
	entries  map[string]Subscription
	revision int64
	readErr  error
	saveErr  error
	saves    int
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		formats:  map[string]string{testTarget: "mihomo"},
		names:    map[string]string{testTarget: testConfig},
		states:   map[string]generation.State{},
		entries:  map[string]Subscription{},
		revision: 7,
	}
}

// publish stores the state a successful publication leaves behind.
func (s *fakeStore) publish(targetID string, artifact []byte) string {
	sum := sha256.Sum256(artifact)
	digest := hex.EncodeToString(sum[:])
	s.states[targetID] = generation.State{Artifact: bytes.Clone(artifact), Digest: digest}
	return digest
}

func (s *fakeStore) TargetDescriptor(_ context.Context, targetID string) (string, string, error) {
	if s.readErr != nil {
		return "", "", s.readErr
	}
	format, ok := s.formats[targetID]
	if !ok {
		return "", "", errors.New("delivery test: target is gone")
	}
	return format, s.names[targetID], nil
}

func (s *fakeStore) TargetFormat(ctx context.Context, targetID string) (string, error) {
	format, _, err := s.TargetDescriptor(ctx, targetID)
	return format, err
}

func (s *fakeStore) PublishedState(_ context.Context, targetID string) (generation.State, error) {
	if s.readErr != nil {
		return generation.State{}, s.readErr
	}
	state, ok := s.states[targetID]
	if !ok {
		return generation.State{}, nil
	}
	return state, nil
}

func (s *fakeStore) Subscription(_ context.Context, targetID string) (Subscription, error) {
	if s.readErr != nil {
		return Subscription{}, s.readErr
	}
	entry, ok := s.entries[targetID]
	if !ok {
		return Subscription{}, nil
	}
	return Subscription{Token: bytes.Clone(entry.Token), Enabled: entry.Enabled}, nil
}

func (s *fakeStore) SaveSubscription(_ context.Context, targetID string, value Subscription, digest []byte) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	sum := sha256.Sum256(value.Token)
	if !bytes.Equal(sum[:], digest) {
		return errors.New("delivery test: stored digest does not describe the token")
	}
	s.saves++
	s.entries[targetID] = Subscription{Token: bytes.Clone(value.Token), Enabled: value.Enabled}
	return nil
}

func (s *fakeStore) SubscriptionTarget(_ context.Context, digest []byte) (string, error) {
	if s.readErr != nil {
		return "", s.readErr
	}
	for targetID, entry := range s.entries {
		if !entry.Enabled {
			continue
		}
		sum := sha256.Sum256(entry.Token)
		if bytes.Equal(sum[:], digest) {
			return targetID, nil
		}
	}
	return "", nil
}

func (s *fakeStore) Revision(context.Context) (int64, error) {
	return s.revision, nil
}

func (s *fakeStore) token(targetID string) []byte {
	return bytes.Clone(s.entries[targetID].Token)
}

func enabled(flag bool) *bool { return &flag }

func TestPlanExportRefusesARequestThatIsNotConfirmed(t *testing.T) {
	service := New(newFakeStore(), nil)
	for name, request := range map[string]ExportRequest{
		"missing confirmation": {TargetID: testTarget, ExpectedDigest: string(make([]byte, 64))},
		"malformed target":     {TargetID: "not-a-target", ExpectedDigest: string(make([]byte, 64)), ConfirmSecrets: true},
		"wrong digest shape":   {TargetID: testTarget, ExpectedDigest: "abc", ConfirmSecrets: true},
	} {
		if _, failed := service.PlanExport(t.Context(), request); failed == nil || failed.Kind != FailureConfirmation {
			t.Errorf("%s: failure = %v, want confirmation required", name, failed)
		}
	}
}

func TestPlanExportRefusesATargetWithoutADeliverableFormat(t *testing.T) {
	store := newFakeStore()
	service := New(store, nil)
	confirmed := ExportRequest{TargetID: testTarget, ExpectedDigest: string(make([]byte, 64)), ConfirmSecrets: true}
	if _, failed := service.PlanExport(t.Context(), ExportRequest{
		TargetID: testOther, ExpectedDigest: confirmed.ExpectedDigest, ConfirmSecrets: true,
	}); failed == nil || failed.Kind != FailureArtifactMissing {
		t.Errorf("an unknown target reported %v, want artifact missing", failed)
	}
	store.formats[testTarget] = "unsupported"
	if _, failed := service.PlanExport(t.Context(), confirmed); failed == nil || failed.Kind != FailureArtifactMissing {
		t.Errorf("an undeliverable format reported %v, want artifact missing", failed)
	}
}

func TestPlanExportNamesTheFileAfterItsConfiguration(t *testing.T) {
	plan, failed := New(newFakeStore(), nil).PlanExport(t.Context(), ExportRequest{
		TargetID: testTarget, ExpectedDigest: string(make([]byte, 64)), ConfirmSecrets: true,
	})
	if failed != nil {
		t.Fatalf("plan refused: %v", failed)
	}
	if plan.Format != "mihomo" || plan.Extension != ".yaml" || plan.Filename != testConfig+".yaml" {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.Media != "application/yaml; charset=utf-8" {
		t.Fatalf("plan media = %q", plan.Media)
	}
}

func TestReadExportVerifiesTheConfirmedDigest(t *testing.T) {
	store := newFakeStore()
	service := New(store, nil)
	digest := store.publish(testTarget, []byte("published bytes"))
	request := ExportRequest{TargetID: testTarget, ExpectedDigest: digest, ConfirmSecrets: true}

	exported, failed := service.ReadExport(t.Context(), request)
	if failed != nil {
		t.Fatalf("confirmed export refused: %v", failed)
	}
	if string(exported.Content) != "published bytes" || exported.Format != "mihomo" || exported.Digest != digest {
		t.Fatalf("export = %+v", exported)
	}

	stale := request
	stale.ExpectedDigest = string(make([]byte, 64))
	if _, failed := service.ReadExport(t.Context(), stale); failed == nil || failed.Kind != FailureDigest {
		t.Errorf("a stale digest reported %v, want digest conflict", failed)
	}

	// A record whose digest does not describe its own bytes is as unsafe as a
	// stale expectation: the caller confirmed bytes it cannot verify.
	store.states[testTarget] = generation.State{Artifact: []byte("tampered"), Digest: digest}
	if _, failed := service.ReadExport(t.Context(), request); failed == nil || failed.Kind != FailureDigest {
		t.Errorf("an unverifiable record reported %v, want digest conflict", failed)
	}

	store.publish(testTarget, nil)
	if _, failed := service.ReadExport(t.Context(), request); failed == nil || failed.Kind != FailureArtifactMissing {
		t.Errorf("a target without published bytes reported %v, want artifact missing", failed)
	}
	delete(store.formats, testTarget)
	if _, failed := service.ReadExport(t.Context(), request); failed == nil || failed.Kind != FailureArtifactMissing {
		t.Errorf("a removed target reported %v, want artifact missing", failed)
	}
}

func TestExportAndSubscriptionServeTheSamePublishedArtifact(t *testing.T) {
	store := newFakeStore()
	service := New(store, nil)
	artifact := []byte("c3ludGhldGlj")
	digest := store.publish(testTarget, artifact)
	store.entries[testTarget] = Subscription{Token: bytes.Repeat([]byte{7}, 32), Enabled: true}

	plan, failed := service.PlanExport(t.Context(), ExportRequest{TargetID: testTarget, ExpectedDigest: digest, ConfirmSecrets: true})
	if failed != nil {
		t.Fatalf("plan refused: %v", failed)
	}
	exported, failed := service.ReadExport(t.Context(), ExportRequest{TargetID: testTarget, ExpectedDigest: digest, ConfirmSecrets: true})
	if failed != nil {
		t.Fatalf("export refused: %v", failed)
	}
	served, failed := service.Serve(t.Context(), store.token(testTarget))
	if failed != nil {
		t.Fatalf("subscription refused: %v", failed)
	}
	if !bytes.Equal(exported.Content, served.Content) || !bytes.Equal(artifact, served.Content) {
		t.Fatal("export and subscription handed out different bytes")
	}
	if plan.Filename != served.Filename || plan.Media != served.Media {
		t.Fatalf("export and subscription disagreed on delivery shape: plan=%+v served=%+v", plan, served)
	}
}

func TestServeDeniesEveryRefusalWithoutRevealingWhy(t *testing.T) {
	store := newFakeStore()
	service := New(store, nil)
	digest := store.publish(testTarget, []byte("published bytes"))
	store.entries[testTarget] = Subscription{Token: bytes.Repeat([]byte{7}, 32), Enabled: true}
	token := store.token(testTarget)
	if _, failed := service.Serve(t.Context(), token); failed != nil {
		t.Fatalf("the enabled credential was refused: %v", failed)
	}

	for name, secret := range map[string][]byte{
		"empty":            nil,
		"unknown":          bytes.Repeat([]byte{9}, 32),
		"one byte differs": append(bytes.Repeat([]byte{7}, 31), 8),
		"short":            token[:31],
	} {
		if _, failed := service.Serve(t.Context(), secret); failed == nil || failed.Kind != FailureDenied {
			t.Errorf("%s secret reported %v, want denied", name, failed)
		}
	}

	store.entries[testTarget] = Subscription{Token: token, Enabled: false}
	if _, failed := service.Serve(t.Context(), token); failed == nil || failed.Kind != FailureDenied {
		t.Errorf("a disabled subscription reported %v, want denied", failed)
	}
	store.entries[testTarget] = Subscription{Token: token, Enabled: true}

	store.formats[testTarget] = "unsupported"
	if _, failed := service.Serve(t.Context(), token); failed == nil || failed.Kind != FailureDenied {
		t.Errorf("an undeliverable format reported %v, want denied", failed)
	}
	store.formats[testTarget] = "mihomo"

	store.states[testTarget] = generation.State{Digest: digest}
	if _, failed := service.Serve(t.Context(), token); failed == nil || failed.Kind != FailureDenied {
		t.Errorf("a target without published bytes reported %v, want denied", failed)
	}
	store.publish(testTarget, []byte("published bytes"))

	delete(store.formats, testTarget)
	if _, failed := service.Serve(t.Context(), token); failed == nil || failed.Kind != FailureDenied {
		t.Errorf("a removed target reported %v, want denied", failed)
	}
}

func TestChangeKeepsTheCredentialAcrossDisableAndEnable(t *testing.T) {
	store := newFakeStore()
	service := New(store, nil)
	store.publish(testTarget, []byte("published bytes"))

	revision, failed := service.Change(t.Context(), Change{TargetID: testTarget, Enabled: enabled(true)})
	if failed != nil {
		t.Fatalf("enable refused: %v", failed)
	}
	if revision != store.revision {
		t.Fatalf("enable reported revision %d, want %d", revision, store.revision)
	}
	first := store.token(testTarget)
	if len(first) != 32 || !store.entries[testTarget].Enabled {
		t.Fatalf("enable did not mint a usable credential: %+v", store.entries[testTarget])
	}

	if _, failed := service.Change(t.Context(), Change{TargetID: testTarget, Enabled: enabled(false)}); failed != nil {
		t.Fatalf("disable refused: %v", failed)
	}
	if !bytes.Equal(store.token(testTarget), first) || store.entries[testTarget].Enabled {
		t.Fatal("disabling a subscription rotated its credential")
	}
	if _, failed := service.Serve(t.Context(), first); failed == nil {
		t.Fatal("a disabled subscription still served its artifact")
	}

	if _, failed := service.Change(t.Context(), Change{TargetID: testTarget, Enabled: enabled(true)}); failed != nil {
		t.Fatalf("re-enable refused: %v", failed)
	}
	if !bytes.Equal(store.token(testTarget), first) {
		t.Fatal("re-enabling a subscription rotated its credential")
	}
	if _, failed := service.Serve(t.Context(), first); failed != nil {
		t.Fatalf("the re-enabled credential was refused: %v", failed)
	}

	if _, failed := service.Change(t.Context(), Change{TargetID: testTarget, Rotate: true}); failed != nil {
		t.Fatalf("rotate refused: %v", failed)
	}
	rotated := store.token(testTarget)
	if bytes.Equal(rotated, first) {
		t.Fatal("rotate kept the old credential")
	}
	if _, failed := service.Serve(t.Context(), first); failed == nil {
		t.Fatal("the revoked credential still served its artifact")
	}
	if _, failed := service.Serve(t.Context(), rotated); failed != nil {
		t.Fatalf("the rotated credential was refused: %v", failed)
	}
}

func TestChangeMintsACredentialForATargetThatNeverHadOne(t *testing.T) {
	store := newFakeStore()
	service := New(store, nil)
	store.publish(testTarget, []byte("published bytes"))
	if _, failed := service.Change(t.Context(), Change{TargetID: testTarget, Enabled: enabled(false)}); failed != nil {
		t.Fatalf("disable refused: %v", failed)
	}
	if token := store.token(testTarget); len(token) != 32 || store.entries[testTarget].Enabled {
		t.Fatalf("a first change did not leave a disabled credential: %+v", store.entries[testTarget])
	}
	if _, failed := service.Serve(t.Context(), store.token(testTarget)); failed == nil {
		t.Fatal("a disabled first credential served its artifact")
	}
}

func TestChangeRefusesWhileTheOwningConfigurationRefreshes(t *testing.T) {
	store := newFakeStore()
	var busy bool
	var refreshErr error
	service := New(store, func(context.Context, string) (bool, error) { return busy, refreshErr })
	busy = true
	if _, failed := service.Change(t.Context(), Change{TargetID: testTarget, Enabled: enabled(true)}); failed == nil || failed.Kind != FailureUpdating {
		t.Errorf("a refresh in flight reported %v, want updating", failed)
	}
	if store.saves != 0 {
		t.Fatal("a refused change still wrote the credential")
	}
	busy = false
	refreshErr = errors.New("delivery test: owner unreadable")
	if _, failed := service.Change(t.Context(), Change{TargetID: testTarget, Enabled: enabled(true)}); failed == nil || failed.Kind != FailureRead {
		t.Errorf("an unreadable owner reported %v, want read failure", failed)
	}
	refreshErr = nil
	if _, failed := service.Change(t.Context(), Change{TargetID: testTarget, Enabled: enabled(true)}); failed != nil {
		t.Fatalf("an idle workspace still refused: %v", failed)
	}
}

func TestChangeValidatesTheTargetAndReportsReadAndWriteFailures(t *testing.T) {
	store := newFakeStore()
	service := New(store, nil)
	if _, failed := service.Change(t.Context(), Change{TargetID: "not-a-target", Rotate: true}); failed == nil || failed.Kind != FailureInvalidTarget {
		t.Errorf("a malformed target reported %v, want invalid target", failed)
	}
	store.readErr = errors.New("delivery test: unreadable")
	if _, failed := service.Change(t.Context(), Change{TargetID: testTarget, Rotate: true}); failed == nil || failed.Kind != FailureRead {
		t.Errorf("an unreadable credential reported %v, want read failure", failed)
	}
	if _, failed := New(store, nil).Credential(t.Context(), testTarget); failed == nil || failed.Kind != FailureRead {
		t.Errorf("an unreadable credential reported %v, want read failure", failed)
	}
	store.readErr = nil
	store.saveErr = errors.New("delivery test: unwritable")
	if _, failed := service.Change(t.Context(), Change{TargetID: testTarget, Rotate: true}); failed == nil || failed.Kind != FailureSave {
		t.Errorf("an unwritable credential reported %v, want save failure", failed)
	}
}
