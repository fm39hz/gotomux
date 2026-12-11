package template_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/fm39hz/gotomux/internal/event"
	"github.com/fm39hz/gotomux/internal/model"
	"github.com/fm39hz/gotomux/internal/sessionguard"
	"github.com/fm39hz/gotomux/internal/store"
	"github.com/fm39hz/gotomux/internal/template"
	"github.com/fm39hz/gotomux/internal/tmux"
)

type mockStorer struct {
	store.Storer
	shapes   map[string]string    // id -> body
	keys     map[string]string    // key -> id
	mirrors  map[string][2]string // id -> {path, sig}
	stickyID string
	presets  map[string]*model.Session
	baseline map[string]*model.Session
	ucalls   []string
	replaced []string
}

func newMockStorer() *mockStorer {
	return &mockStorer{
		shapes:   map[string]string{},
		keys:     map[string]string{},
		mirrors:  map[string][2]string{},
		presets:  map[string]*model.Session{},
		baseline: map[string]*model.Session{},
	}
}

func (m *mockStorer) SaveBaseline(s *model.Session) error {
	if m.baseline == nil {
		m.baseline = map[string]*model.Session{}
	}
	m.baseline[s.Name] = s
	return nil
}

func (m *mockStorer) SaveInitialBaseline(s *model.Session) error {
	if err := m.SaveBaseline(s); err != nil {
		return err
	}
	return m.BindPresetIdentity(s)
}

func (m *mockStorer) SaveReplacementBaseline(s *model.Session, replacedLogicalID string) error {
	if _, ok := m.presets[s.Name]; ok {
		return errors.New("a preset now owns this name")
	}
	if current := m.baseline[s.Name]; current != nil && current.LogicalID != replacedLogicalID {
		return errors.New("baseline changed concurrently")
	}
	m.replaced = append(m.replaced, replacedLogicalID)
	return m.SaveBaseline(s)
}

func (m *mockStorer) BindPresetIdentity(s *model.Session) error {
	if m.presets == nil {
		m.presets = map[string]*model.Session{}
	}
	m.presets[s.Name] = cloneMockSession(s)
	return nil
}

func (m *mockStorer) GetBaseline(name string) (*model.Session, error) {
	return m.baseline[name], nil
}

func (m *mockStorer) GetShapeMeta(id string) (store.ShapeMeta, bool) {
	body, ok := m.shapes[id]
	if !ok {
		return store.ShapeMeta{}, false
	}
	mp := m.mirrors[id]
	return store.ShapeMeta{Body: body, MirrorPath: mp[0], MirrorSig: mp[1]}, true
}

func (m *mockStorer) SetShapeMirror(id, path, sig string) error {
	m.mirrors[id] = [2]string{path, sig}
	return nil
}

func (m *mockStorer) StickyID() string {
	if m.stickyID == "" {
		return "default"
	}
	return m.stickyID
}

func (m *mockStorer) SetSticky(id string) error {
	m.stickyID = id
	return nil
}

func (m *mockStorer) UpsertShapeByID(id, key, body string) error {
	m.shapes[id] = body
	m.keys[key] = id
	return nil
}

func (m *mockStorer) GetShape(id string) (string, bool) {
	b, ok := m.shapes[id]
	return b, ok
}

func (m *mockStorer) GetShapeByKey(key string) (string, string, bool) {
	id, ok := m.keys[key]
	if !ok {
		return "", "", false
	}
	return id, m.shapes[id], true
}

func (m *mockStorer) StickShape(shapeID, shapeKey, shapeBody string) (string, bool, error) {
	m.shapes[shapeID] = shapeBody
	m.keys[shapeKey] = shapeID
	m.stickyID = shapeID
	return shapeID, true, nil
}

func (m *mockStorer) SaveFreeze(p *model.Session, shapeID, shapeKey, shapeBody string, setSticky bool) (string, bool, error) {
	m.shapes[shapeID] = shapeBody
	m.keys[shapeKey] = shapeID
	m.presets[p.Name] = p
	if setSticky {
		m.stickyID = shapeID
	}
	return shapeID, true, nil
}

func (m *mockStorer) SaveFreezeWithBaseline(p, baseline *model.Session, shapeID, shapeKey, shapeBody string, setSticky bool) (string, bool, error) {
	id, created, err := m.SaveFreeze(p, shapeID, shapeKey, shapeBody, setSticky)
	if err == nil && baseline != nil {
		err = m.SaveBaseline(baseline)
	}
	return id, created, err
}

func (m *mockStorer) RememberShapeOnly(shapeID, shapeKey, shapeBody string) (string, bool, error) {
	m.shapes[shapeID] = shapeBody
	m.keys[shapeKey] = shapeID
	return shapeID, true, nil
}

func (m *mockStorer) Get(name string) (*model.Session, error) {
	p, ok := m.presets[name]
	if !ok {
		return nil, nil
	}
	return p, nil
}

func (m *mockStorer) Touch(name string) error {
	m.ucalls = append(m.ucalls, "touch:"+name)
	return nil
}

func (m *mockStorer) RecordFork(key, body string) error             { return nil }
func (m *mockStorer) RecordPlacement(shapeID, pattern string) error { return nil }
func (m *mockStorer) BestPlacement(shapeID string) (string, bool)   { return "", false }
func (m *mockStorer) ListShapes() ([]string, error) {
	var ids []string
	for id := range m.shapes {
		ids = append(ids, id)
	}
	return ids, nil
}

type mockConnector struct {
	tmux.Connector
	has       bool
	hasName   func(string) bool
	loadCall  atomic.Int32
	onConnect func()
	session   *model.Session
}

func (m *mockConnector) ListLive(ctx context.Context) ([]tmux.LiveSession, error) {
	if !m.has {
		return nil, nil
	}
	if m.session != nil {
		return []tmux.LiveSession{{Name: m.session.Name, ID: m.session.TmuxID, Path: m.session.Cwd, ServerKey: m.session.ServerKey, LogicalID: m.session.LogicalID}}, nil
	}
	return []tmux.LiveSession{{Name: "my-session", ID: "$1", Path: "/tmp", ServerKey: "mock-server"}}, nil
}
func (m *mockConnector) ConnectObserved(ctx context.Context, runtimeID, serverKey string) error {
	return m.Connect(ctx, runtimeID, "")
}
func (m *mockConnector) Has(ctx context.Context, name string) bool {
	if m.hasName != nil {
		return m.hasName(name)
	}
	return m.has
}
func (m *mockConnector) Connect(ctx context.Context, name, cwd string) error {
	if m.onConnect != nil {
		m.onConnect()
	}
	return nil
}
func (m *mockConnector) Freeze(ctx context.Context, name string) (*model.Session, error) {
	if m.session == nil {
		m.session = &model.Session{Name: name, Cwd: "/tmp", TmuxID: "$1", ServerKey: "mock-server", Windows: []model.Window{{Idx: 0, Name: "shell", Cwd: "/tmp", TmuxID: "@1", Panes: []model.Pane{{Idx: 0, Cwd: "/tmp", TmuxID: "%1"}}}}}
	}
	return cloneMockSession(m.session), nil
}

func (m *mockConnector) Load(ctx context.Context, p *model.Session) error {
	m.loadCall.Add(1)
	copy := cloneMockSession(p)
	copy.TmuxID, copy.ServerKey = "$1", "mock-server"
	if len(copy.Windows) == 0 {
		copy.Windows = []model.Window{{Idx: 0, Name: "shell", Cwd: "/tmp", Panes: []model.Pane{{Idx: 0, Cwd: "/tmp"}}}}
	}
	for wi := range copy.Windows {
		copy.Windows[wi].Idx = wi
		p.Windows[wi].TmuxID = "@" + string(rune('1'+wi))
		copy.Windows[wi].TmuxID = "@" + string(rune('1'+wi))
		for pi := range copy.Windows[wi].Panes {
			copy.Windows[wi].Panes[pi].Idx = pi
			p.Windows[wi].Panes[pi].TmuxID = "%" + string(rune('1'+wi*10+pi))
			copy.Windows[wi].Panes[pi].TmuxID = "%" + string(rune('1'+wi*10+pi))
		}
	}
	m.session = copy
	p.TmuxID, p.ServerKey = copy.TmuxID, copy.ServerKey
	return nil
}

func cloneMockSession(s *model.Session) *model.Session {
	if s == nil {
		return nil
	}
	copy := *s
	copy.Windows = append([]model.Window(nil), s.Windows...)
	for i := range copy.Windows {
		copy.Windows[i].Panes = append([]model.Pane(nil), s.Windows[i].Panes...)
	}
	return &copy
}

func (m *mockConnector) Observe(ctx context.Context, name string) (*model.Snapshot, error) {
	s, err := m.Freeze(ctx, name)
	if err != nil {
		return nil, err
	}
	snapshot := &model.Snapshot{ServerKey: s.ServerKey, Complete: true, Target: model.ObserveSession(*s), TargetSessionID: s.TmuxID}
	snapshot.Sessions = []model.SessionIdentity{{Name: s.Name, LogicalID: s.LogicalID, RuntimeID: s.TmuxID}}
	snapshot.Objects = append(snapshot.Objects, model.ObjectIdentity{Kind: "session", LogicalID: s.LogicalID, RuntimeID: s.TmuxID})
	for _, w := range s.Windows {
		snapshot.Objects = append(snapshot.Objects, model.ObjectIdentity{Kind: "window", SlotID: w.SlotID, RuntimeID: w.TmuxID})
		snapshot.Memberships = append(snapshot.Memberships, model.WindowMembership{SessionID: s.TmuxID, WindowID: w.TmuxID, Index: w.Idx})
		for _, p := range w.Panes {
			snapshot.Objects = append(snapshot.Objects, model.ObjectIdentity{Kind: "pane", SlotID: p.SlotID, RuntimeID: p.TmuxID, ParentID: w.TmuxID})
		}
	}
	return snapshot, nil
}

func (m *mockConnector) SetStableID(ctx context.Context, kind tmux.IdentityKind, runtimeID, logicalID string) error {
	s, err := m.Freeze(ctx, "")
	if err != nil {
		return err
	}
	switch kind {
	case tmux.IdentitySession:
		s.LogicalID = logicalID
	case tmux.IdentityWindow:
		for i := range s.Windows {
			if s.Windows[i].TmuxID == runtimeID {
				s.Windows[i].SlotID = logicalID
			}
		}
	case tmux.IdentityPane:
		for wi := range s.Windows {
			for pi := range s.Windows[wi].Panes {
				if s.Windows[wi].Panes[pi].TmuxID == runtimeID {
					s.Windows[wi].Panes[pi].SlotID = logicalID
				}
			}
		}
	}
	m.session = s
	return nil
}

func TestFreezeRemember(t *testing.T) {
	st := newMockStorer()
	ctl := &mockConnector{}
	bus := event.New()
	template.SetEventBus(bus)

	var events int
	bus.On(event.FreezeDone, func(ctx context.Context, args ...any) {
		events++
	})

	sid, created, err := template.FreezeRemember(ctl, st, "my-session")
	if err != nil {
		t.Fatalf("FreezeRemember: %v", err)
	}
	if sid == "" {
		t.Error("FreezeRemember returned empty shapeID")
	}
	if !created {
		t.Error("FreezeRemember should create new shape")
	}
	if events != 1 {
		t.Errorf("events = %d, want 1", events)
	}
	// shape should be sticky after FreezeSave default path (no setSticky)
	if s := st.StickyID(); s != "default" {
		t.Errorf("sticky should remain default, got %q", s)
	}
}

func TestFreezeSave(t *testing.T) {
	st := newMockStorer()
	s := &model.Session{
		Name: "test", LogicalID: "00000000-0000-4000-8000-000000000001", SchemaVersion: model.CurrentBaselineSchemaVersion, Cwd: "/tmp",
		Windows: []model.Window{
			{SlotID: "00000000-0000-4000-8000-000000000002", Name: "editor", Panes: []model.Pane{{SlotID: "00000000-0000-4000-8000-000000000003", Cmd: "nvim"}}},
		},
	}
	shapeID, created, err := template.FreezeSave(st, s, true)
	if err != nil {
		t.Fatalf("FreezeSave: %v", err)
	}
	if shapeID == "" {
		t.Fatal("FreezeSave returned empty shapeID")
	}
	if !created {
		t.Error("FreezeSave should create new shape")
	}
	if st.StickyID() != shapeID {
		t.Errorf("sticky = %q, want %q", st.StickyID(), shapeID)
	}
}

func TestStickFrom(t *testing.T) {
	st := newMockStorer()
	p := &model.Session{
		Name: "test-session", Cwd: "/tmp",
		Windows: []model.Window{
			{Name: "code", Panes: []model.Pane{{Cmd: "nvim"}}},
			{Name: "term", Panes: []model.Pane{{}}},
		},
	}
	id, created, err := template.StickFrom(st, p)
	if err != nil {
		t.Fatalf("StickFrom: %v", err)
	}
	if id == "" {
		t.Fatal("StickFrom returned empty id")
	}
	if !created {
		t.Error("StickFrom should create new shape")
	}
	if st.StickyID() != id {
		t.Errorf("sticky id = %q, want %q", st.StickyID(), id)
	}
}

func TestLoadActiveDefault(t *testing.T) {
	st := newMockStorer()
	p, sid, err := template.LoadActive(st)
	if err != nil {
		t.Fatalf("LoadActive: %v", err)
	}
	if p == nil {
		t.Fatal("LoadActive returned nil preset")
	}
	if sid != "default" {
		t.Errorf("sid = %q, want default", sid)
	}
	if p.Name != "default" {
		t.Errorf("preset name = %q, want default", p.Name)
	}
}

func TestLoadActiveSticky(t *testing.T) {
	st := newMockStorer()
	p := &model.Session{
		Name: "my-session", Cwd: "/tmp",
		Windows: []model.Window{
			{Name: "editor", Panes: []model.Pane{{Cmd: "nvim"}}},
		},
	}
	sid, _, err := template.StickFrom(st, p)
	if err != nil {
		t.Fatalf("StickFrom: %v", err)
	}

	loaded, gotSid, err := template.LoadActive(st)
	if err != nil {
		t.Fatalf("LoadActive: %v", err)
	}
	if loaded == nil {
		t.Fatal("LoadActive returned nil")
	}
	if gotSid != sid {
		t.Errorf("sid = %q, want %q", gotSid, sid)
	}
}

func TestConnectProjectExisting(t *testing.T) {
	st := newMockStorer()
	ctl := &mockConnector{has: true}
	err := template.ConnectProject(ctl, st, "my-session", "/tmp")
	if err != nil {
		t.Fatalf("ConnectProject: %v", err)
	}
	if ctl.loadCall.Load() != 0 {
		t.Error("ConnectPreset should not be called when session exists")
	}
}

func TestConnectProjectPreset(t *testing.T) {
	st := newMockStorer()
	st.presets["my-session"] = &model.Session{Name: "my-session", Cwd: "/tmp", Windows: []model.Window{{Name: "shell", Cwd: "/tmp", Panes: []model.Pane{{Cwd: "/tmp"}}}}}
	ctl := &mockConnector{onConnect: func() {
		if st.baseline["my-session"] == nil {
			t.Error("attach started before baseline was recorded")
		}
	}}
	err := template.ConnectProject(ctl, st, "my-session", "/tmp")
	if err != nil {
		t.Fatalf("ConnectProject: %v", err)
	}
	if ctl.loadCall.Load() != 1 {
		t.Errorf("ConnectPreset called %d times, want 1", ctl.loadCall.Load())
	}
	if st.baseline["my-session"] == nil {
		t.Fatal("loaded preset baseline was not recorded before connect")
	}
}

func TestConnectPresetAssignsFreshLogicalTreeForEachPresetInstance(t *testing.T) {
	st := newMockStorer()
	ctl := &mockConnector{}
	tmpl := &model.Session{Name: "first", Cwd: "/tmp", LogicalID: "00000000-0000-4000-8000-000000000001", Windows: []model.Window{{Name: "editor", SlotID: "00000000-0000-4000-8000-000000000002", Panes: []model.Pane{{Cmd: "nvim", SlotID: "00000000-0000-4000-8000-000000000003"}}}}}
	if err := template.ConnectPreset(ctl, st, tmpl); err != nil {
		t.Fatalf("connect first instance: %v", err)
	}
	first := cloneMockSession(st.baseline["first"])
	tmpl.Name = "second"
	if err := template.ConnectPreset(ctl, st, tmpl); err != nil {
		t.Fatalf("connect second instance: %v", err)
	}
	second := st.baseline["second"]
	if first.LogicalID == second.LogicalID || first.Windows[0].SlotID == second.Windows[0].SlotID || first.Windows[0].Panes[0].SlotID == second.Windows[0].Panes[0].SlotID {
		t.Fatalf("preset instances reused logical identity: first=%+v second=%+v", first, second)
	}
}

func TestConnectProjectBake(t *testing.T) {
	st := newMockStorer()
	ctl := &mockConnector{onConnect: func() {
		if st.baseline["new-session"] == nil {
			t.Error("attach started before baked baseline was recorded")
		}
	}}
	err := template.ConnectProject(ctl, st, "new-session", "/tmp")
	if err != nil {
		t.Fatalf("ConnectProject: %v", err)
	}
	if ctl.loadCall.Load() != 1 {
		t.Errorf("ConnectPreset called %d times, want 1", ctl.loadCall.Load())
	}
	if st.baseline["new-session"] == nil {
		t.Fatal("baked session baseline was not recorded before connect")
	}
}

func TestFreezeRememberNilCtl(t *testing.T) {
	_, _, err := template.FreezeRemember(nil, newMockStorer(), "x")
	if err == nil {
		t.Error("expected error for nil ctl")
	}
}

func TestConnectProjectNilCtl(t *testing.T) {
	err := template.ConnectProject(nil, newMockStorer(), "x", "/tmp")
	if err == nil {
		t.Error("expected error for nil ctl")
	}
}

func TestConnectPresetDoesNotReplaceFrozenDesiredState(t *testing.T) {
	st := newMockStorer()
	recipe := &model.Session{Name: "revision", Cwd: "/tmp", LogicalID: "00000000-0000-4000-8000-000000000001", Windows: []model.Window{{Name: "shell", Cwd: "/tmp", SlotID: "00000000-0000-4000-8000-000000000002", Panes: []model.Pane{{Cwd: "/tmp", Cmd: "new-command", SlotID: "00000000-0000-4000-8000-000000000003"}}}}}
	st.presets[recipe.Name] = cloneMockSession(recipe)
	frozen := cloneMockSession(recipe)
	frozen.Windows[0].Panes[0].Cmd = "frozen-command"
	st.baseline[recipe.Name] = frozen
	if err := template.ConnectPreset(&mockConnector{}, st, recipe); err != nil {
		t.Fatal(err)
	}
	if st.baseline[recipe.Name].Windows[0].Panes[0].Cmd != "frozen-command" {
		t.Fatal("loading an edited recipe overwrote frozen desired state")
	}
}

func TestConnectPresetPersistsIdentityRestoredFromExactLegacyBaseline(t *testing.T) {
	st := newMockStorer()
	id := "00000000-0000-4000-8000-000000000001"
	windowID := "00000000-0000-4000-8000-000000000002"
	paneID := "00000000-0000-4000-8000-000000000003"
	legacy := &model.Session{Name: "legacy", Cwd: "/work/legacy", Windows: []model.Window{{Idx: 0, Name: "shell", Cwd: "/work/legacy", Panes: []model.Pane{{Idx: 0, Cwd: "/work/legacy", Cmd: "bash"}}}}}
	frozen := cloneMockSession(legacy)
	frozen.LogicalID = id
	frozen.Windows[0].SlotID = windowID
	frozen.Windows[0].Panes[0].SlotID = paneID
	st.presets[legacy.Name] = cloneMockSession(legacy)
	st.baseline[legacy.Name] = frozen

	if err := template.ConnectPreset(&mockConnector{}, st, cloneMockSession(legacy)); err != nil {
		t.Fatal(err)
	}
	bound := st.presets[legacy.Name]
	if bound.LogicalID != id || bound.Windows[0].SlotID != windowID || bound.Windows[0].Panes[0].SlotID != paneID {
		t.Fatalf("verified legacy preset identity was not persisted: %+v", bound)
	}
}

func TestConnectPresetFindsRenamedLogicalOwner(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	connected := false
	ctl := &mockConnector{has: true, session: &model.Session{Name: "renamed", LogicalID: id, TmuxID: "$8", ServerKey: "mock-server", Cwd: "/tmp"}, onConnect: func() { connected = true }}
	if err := template.ConnectPreset(ctl, newMockStorer(), &model.Session{Name: "old-name", LogicalID: id, Cwd: "/tmp"}); err != nil {
		t.Fatal(err)
	}
	if !connected || ctl.loadCall.Load() != 0 {
		t.Fatal("renamed logical owner was not attached directly")
	}
}

func (m *mockStorer) GetRecipe(name string) (model.Recipe, error) {
	session, err := m.Get(name)
	if err != nil || session == nil {
		return model.Recipe{}, err
	}
	return model.RecipeFromSession(*session), nil
}

func (m *mockStorer) NormalizeRecipeIdentity(recipe, baseline model.Recipe) (model.Recipe, error) {
	restored, err := model.RestoreRecipeIdentity(recipe, baseline)
	if err != nil {
		return model.Recipe{}, err
	}
	session := restored.Session()
	return restored, m.BindPresetIdentity(&session)
}

func TestFreezeObservedRejectsReusedNameBeforeIdentityWrites(t *testing.T) {
	ctl := &mockConnector{session: &model.Session{Name: "work", TmuxID: "$9", ServerKey: "server", Windows: []model.Window{{TmuxID: "@9", Panes: []model.Pane{{TmuxID: "%9"}}}}}}
	st := newMockStorer()
	_, _, err := template.FreezeObserved(ctl, st, "work", model.EntityIdentity{RuntimeID: "$1", ServerKey: "server"})
	if err == nil {
		t.Fatal("freeze accepted replacement session under reused name")
	}
	if ctl.session.LogicalID != "" || len(st.presets) != 0 {
		t.Fatal("rejected receipt mutated identity or store")
	}
}

func TestPresetConnectReleasesMutationLockBeforeInteractiveAttach(t *testing.T) {
	st := newMockStorer()
	ctl := &mockConnector{}
	called := false
	ctl.onConnect = func() {
		called = true
		// This callback runs before ConnectObserved returns, exactly while an
		// interactive attach would still be blocking the parent process.
		release, err := sessionguard.Acquire(ctl.session.ServerKey, ctl.session.TmuxID)
		if err != nil {
			t.Errorf("interactive attach still holds mutation lock: %v", err)
			return
		}
		defer release()
		if st.baseline["attach-lock"] == nil {
			t.Error("lock released before baseline was persisted")
		}
	}
	recipe := &model.Session{Name: "attach-lock", Cwd: "/tmp", Windows: []model.Window{{Name: "shell", Cwd: "/tmp", Panes: []model.Pane{{Cwd: "/tmp"}}}}}
	if err := template.ConnectPreset(ctl, st, recipe); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("attach did not run")
	}
}

func orphanBaseline(name, cwd string) *model.Session {
	return &model.Session{Name: name, Cwd: cwd, LogicalID: "00000000-0000-4000-8000-0000000000a1", Windows: []model.Window{{Name: "shell", Cwd: cwd, SlotID: "00000000-0000-4000-8000-0000000000a2", Panes: []model.Pane{{Cwd: cwd, SlotID: "00000000-0000-4000-8000-0000000000a3"}}}}}
}

// Zoxide/Create -> session dies -> Zoxide/Create again: the baseline left by the
// first instance has no preset and no live owner, so it must not lock the name.
func TestConnectProjectReplacesOrphanedBaseline(t *testing.T) {
	st := newMockStorer()
	orphan := orphanBaseline("notes", "/tmp")
	st.baseline[orphan.Name] = orphan
	ctl := &mockConnector{}
	if err := template.ConnectProject(ctl, st, "notes", "/tmp"); err != nil {
		t.Fatalf("orphaned baseline blocked a fresh create: %v", err)
	}
	if ctl.loadCall.Load() != 1 {
		t.Fatalf("fresh instance not created: load calls %d", ctl.loadCall.Load())
	}
	got := st.baseline["notes"]
	if got == nil || got.LogicalID == "" || got.LogicalID == orphan.LogicalID {
		t.Fatalf("baseline not replaced by the new instance: %+v", got)
	}
	if len(st.replaced) != 1 || st.replaced[0] != orphan.LogicalID {
		t.Fatalf("replacement did not name the orphaned identity: %v", st.replaced)
	}
}

func TestConnectProjectAttachesRenamedLogicalOwner(t *testing.T) {
	st := newMockStorer()
	orphan := orphanBaseline("notes", "/tmp")
	st.baseline[orphan.Name] = orphan
	connected := false
	ctl := &mockConnector{
		has:       true,
		hasName:   func(name string) bool { return name == "renamed" },
		session:   &model.Session{Name: "renamed", LogicalID: orphan.LogicalID, TmuxID: "$7", ServerKey: "mock-server", Cwd: "/tmp"},
		onConnect: func() { connected = true },
	}
	if err := template.ConnectProject(ctl, st, "notes", "/tmp"); err != nil {
		t.Fatal(err)
	}
	if !connected || ctl.loadCall.Load() != 0 || len(st.replaced) != 0 {
		t.Fatalf("renamed live owner was duplicated instead of attached: connected=%v loads=%d replaced=%v", connected, ctl.loadCall.Load(), st.replaced)
	}
}

func TestConnectProjectRefusesRenamedOwnerOfAnotherProject(t *testing.T) {
	st := newMockStorer()
	orphan := orphanBaseline("notes", "/tmp")
	st.baseline[orphan.Name] = orphan
	other := t.TempDir()
	ctl := &mockConnector{
		has:     true,
		hasName: func(name string) bool { return name == "renamed" },
		session: &model.Session{Name: "renamed", LogicalID: orphan.LogicalID, TmuxID: "$7", ServerKey: "mock-server", Cwd: other},
	}
	if err := template.ConnectProject(ctl, st, "notes", "/tmp"); err == nil {
		t.Fatal("attached a live owner from another project")
	}
	if ctl.loadCall.Load() != 0 || st.baseline["notes"].LogicalID != orphan.LogicalID {
		t.Fatal("refused connect still created an instance or touched the baseline")
	}
}
