// Package views makes the chart view a server resource that the human and
// agents share (plan D11), with the access model of D17 and §4.8: owner
// tokens, scoped agent keys, an activity log, per-view undo, revoke. State is
// saved to state.json on shutdown and loaded at start (D13).
package views

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Range is a visible time range, Unix seconds.
type Range struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

// View is what the human sees on one chart.
type View struct {
	ID          string       `json:"id"`
	Symbol      string       `json:"symbol"`
	TF          string       `json:"tf"`
	Mode        string       `json:"mode"` // "fixed" or "auto"
	Range       Range        `json:"range"`
	Follow      bool         `json:"follow_live"`
	Indicators  []string     `json:"indicators"`
	Window      string       `json:"window"`
	Annotations []Annotation `json:"annotations"`
	Rev         int64        `json:"rev"`
}

// Author says who made a change.
type Author struct {
	Kind  string `json:"kind"` // "human" or "agent"
	Name  string `json:"name"`
	KeyID string `json:"key_id,omitempty"`
}

// Point is a (time, price) coordinate: annotations never use bar indices,
// so they survive any timeframe change (plan §4.4).
type Point struct {
	T     int64   `json:"t"`
	Price float64 `json:"price"`
}

// Annotation is a mark on the chart. Label and reason are untrusted text
// (plan §4.6): plain text, length-limited, always shown with their author.
type Annotation struct {
	ID        string   `json:"id"`
	Author    Author   `json:"author"`
	Type      string   `json:"type"` // level, trend_line, zone, marker, note
	Price     *float64 `json:"price,omitempty"`
	Points    []Point  `json:"points,omitempty"`
	PriceFrom *float64 `json:"price_from,omitempty"`
	PriceTo   *float64 `json:"price_to,omitempty"`
	T         *int64   `json:"t,omitempty"`
	Label     string   `json:"label"`
	Reason    string   `json:"reason"`
	Created   int64    `json:"created"`
	Kept      bool     `json:"kept,omitempty"` // the human took it over
}

// Activity is one agent action, shown in the Activity panel.
type Activity struct {
	ID      string `json:"id"`
	At      int64  `json:"at"` // Unix ms
	ViewID  string `json:"view_id"`
	Agent   Author `json:"agent"`
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
	Reason  string `json:"reason,omitempty"`
	// Read is the time range an agent read (the reading band, docs/design.md §7).
	Read *Range `json:"read,omitempty"`
	// Undoable control actions restore the view as it was before them.
	Undoable   bool   `json:"undoable,omitempty"`
	Undone     bool   `json:"undone,omitempty"`
	Annotation string `json:"annotation,omitempty"`
}

// Scope is what a key allows (each includes the previous, §4.8).
type Scope int

const (
	ScopeRead Scope = iota + 1
	ScopeAnnotate
	ScopeControl
)

func (s Scope) String() string {
	switch s {
	case ScopeRead:
		return "read"
	case ScopeAnnotate:
		return "annotate"
	case ScopeControl:
		return "control"
	}
	return "none"
}

// ParseScope reads "read", "annotate" or "control".
func ParseScope(s string) (Scope, bool) {
	switch strings.ToLower(s) {
	case "read":
		return ScopeRead, true
	case "annotate":
		return ScopeAnnotate, true
	case "control":
		return ScopeControl, true
	}
	return 0, false
}

// Key is an agent's access to one view. Only the token's hash is kept.
type Key struct {
	ID      string `json:"id"`
	ViewID  string `json:"view_id"`
	Scope   Scope  `json:"scope"`
	Label   string `json:"label"`
	Expires int64  `json:"expires"` // Unix s
	Created int64  `json:"created"`
	Revoked bool   `json:"revoked,omitempty"`
	Hash    string `json:"hash"`
}

// KeyInfo is a key as shown to its view's owner.
type KeyInfo struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Scope   string `json:"scope"`
	Expires int64  `json:"expires"`
	Revoked bool   `json:"revoked"`
}

func (k *Key) info() KeyInfo {
	return KeyInfo{ID: k.ID, Label: k.Label, Scope: k.Scope.String(), Expires: k.Expires, Revoked: k.Revoked}
}

// Listener receives the changes of a view (the hub's browser sessions).
type Listener interface {
	ViewChanged(v View, by Author)
	ActivityAdded(a Activity)
	KeysChanged(viewID string, keys []KeyInfo)
}

// maxViews bounds the views held; a variable so tests can lower it.
var maxViews = 10_000

const (
	maxHistory      = 20
	maxActivity     = 200
	maxAnnotations  = 50
	maxLabel        = 80
	maxReason       = 240
	maxKeysPerView  = 20
	defaultKeyHours = 1
)

type viewState struct {
	View     View
	Owner    string     // sha256 of the owner token
	History  []snapshot // previous states for undo
	Activity []Activity
	Created  int64
	Used     int64 // last access, Unix s: eviction takes the least recently used
}

// snapshot is what Undo needs for one agent action: the fields it changed,
// with their previous values, and the indicators it added and removed.
// Only those are restored, so the human's own later changes stay (§4.8).
type snapshot struct {
	ActivityID string
	View       View     // the view before the action
	Changed    []string // symbol, tf, mode, range, follow
	Added      []string // indicators the action added
	Removed    []string // indicators the action removed
}

// Errors.
var (
	ErrFull         = errors.New("too many views on this server; try again later")
	ErrNotFound     = errors.New("view not found")
	ErrNotOwner     = errors.New("not the owner of this view")
	ErrUnauthorized = errors.New("missing, unknown, expired or revoked key")
	ErrForbidden    = errors.New("the key's scope does not allow this")
	ErrInvalid      = errors.New("invalid request")
)

// Store holds every view, key and activity in memory.
type Store struct {
	mu        sync.Mutex
	saveMu    sync.Mutex // one Save at a time: they share the .tmp file
	views     map[string]*viewState
	keys      map[string]*Key // by ID
	listeners map[string]map[Listener]struct{}
	now       func() time.Time
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{
		views:     map[string]*viewState{},
		keys:      map[string]*Key{},
		listeners: map[string]map[Listener]struct{}{},
		now:       time.Now,
	}
}

// NewToken returns a random 128-bit token with a prefix.
func NewToken(prefix string) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func sameHash(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// Create makes a view owned by whoever holds ownerToken.
func (s *Store) Create(ownerToken string, init View) (View, error) {
	if len(ownerToken) < 16 {
		return View{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.views) >= maxViews && !s.evictUnused() {
		return View{}, ErrFull
	}
	v := normalize(init)
	v.ID = NewToken("v_")[:14]
	v.Rev = 1
	if v.Annotations == nil {
		v.Annotations = []Annotation{}
	}
	now := s.now().Unix()
	s.views[v.ID] = &viewState{View: v, Owner: hashToken(ownerToken), Created: now, Used: now}
	return v, nil
}

// evictUnused drops the least recently used view that nobody watches and no
// live key belongs to. A view somebody uses is never evicted, so creating
// views in a loop cannot wipe the human's (review 2026-12-13).
func (s *Store) evictUnused() bool {
	live := map[string]bool{}
	now := s.now().Unix()
	for _, k := range s.keys {
		if !k.Revoked && now < k.Expires {
			live[k.ViewID] = true
		}
	}
	var victim string
	var at int64 = 1 << 62
	for id, vs := range s.views {
		if len(s.listeners[id]) > 0 || live[id] {
			continue
		}
		if vs.Used < at {
			victim, at = id, vs.Used
		}
	}
	if victim == "" {
		return false
	}
	delete(s.views, victim)
	for id, k := range s.keys {
		if k.ViewID == victim {
			delete(s.keys, id)
		}
	}
	return true
}

func (vs *viewState) touch(now time.Time) { vs.Used = now.Unix() }

const (
	maxIndicators   = 16
	maxIndicatorLen = 32
)

// cleanList keeps at most maxIndicators plain, short, distinct entries.
func cleanList(in []string) []string {
	out := make([]string, 0, min(len(in), maxIndicators))
	for _, x := range in {
		x = cleanText(x, maxIndicatorLen)
		if x != "" && !slices.Contains(out, x) && len(out) < maxIndicators {
			out = append(out, x)
		}
	}
	return out
}

func normalize(v View) View {
	v.Symbol = cleanText(v.Symbol, maxIndicatorLen)
	v.TF = cleanText(v.TF, 8)
	v.Indicators = cleanList(v.Indicators)
	if v.Mode != "auto" {
		v.Mode = "fixed"
	}
	if v.Window == "" {
		v.Window = "main"
	}
	if v.Indicators == nil {
		v.Indicators = []string{}
	}
	return v
}

// Get returns a copy of a view.
func (s *Store) Get(id string) (View, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	vs, ok := s.views[id]
	if !ok {
		return View{}, false
	}
	vs.touch(s.now())
	return clone(vs.View), true
}

// IsOwner reports whether token owns view id.
func (s *Store) IsOwner(id, token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	vs, ok := s.views[id]
	return ok && token != "" && sameHash(vs.Owner, hashToken(token))
}

// Report records the browser's own state (symbol, timeframe, range,
// indicators). It is the human's view, so there is no activity and no undo.
func (s *Store) Report(id, ownerToken string, p Patch) (View, error) {
	s.mu.Lock()
	vs, ok := s.views[id]
	if !ok {
		s.mu.Unlock()
		return View{}, ErrNotFound
	}
	if !sameHash(vs.Owner, hashToken(ownerToken)) {
		s.mu.Unlock()
		return View{}, ErrNotOwner
	}
	p.apply(&vs.View)
	vs.View.Rev++
	vs.touch(s.now())
	v := clone(vs.View)
	// Listeners are told under the lock, so every one sees the revisions in
	// order; they only queue messages and never call back into the store.
	for _, l := range s.listenersOf(id) {
		// "report": the browser's own state; browsers do not apply it back.
		l.ViewChanged(v, Author{Kind: "report", Name: "you"})
	}
	s.mu.Unlock()
	return v, nil
}

// Patch is a change to a view. Nil fields stay as they are; indicators are
// added and removed, never replaced, so a model cannot drop the human's
// indicators by omission (plan §4.6).
type Patch struct {
	Symbol           *string  `json:"symbol,omitempty"`
	TF               *string  `json:"tf,omitempty"`
	Mode             *string  `json:"mode,omitempty"`
	Range            *Range   `json:"range,omitempty"`
	Follow           *bool    `json:"follow_live,omitempty"`
	AddIndicators    []string `json:"add_indicators,omitempty"`
	RemoveIndicators []string `json:"remove_indicators,omitempty"`
	// Indicators replaces the list; only the owner's own reports use it.
	Indicators []string `json:"indicators,omitempty"`
}

func (p Patch) apply(v *View) {
	if p.Symbol != nil {
		v.Symbol = cleanText(*p.Symbol, maxIndicatorLen)
	}
	if p.TF != nil {
		v.TF = cleanText(*p.TF, 8)
	}
	if p.Mode != nil && (*p.Mode == "fixed" || *p.Mode == "auto") {
		v.Mode = *p.Mode
	}
	if p.Range != nil && p.Range.To > p.Range.From {
		v.Range = *p.Range
		if p.Follow == nil {
			v.Follow = false // a range set by hand or by an agent stops following
		}
	}
	if p.Follow != nil {
		v.Follow = *p.Follow
	}
	if p.Indicators != nil {
		v.Indicators = cleanList(p.Indicators)
	}
	for _, ind := range cleanList(p.AddIndicators) {
		if !slices.ContainsFunc(v.Indicators, func(x string) bool { return strings.EqualFold(x, ind) }) && len(v.Indicators) < maxIndicators {
			v.Indicators = append(v.Indicators, ind)
		}
	}
	for _, ind := range cleanList(p.RemoveIndicators) {
		v.Indicators = slices.DeleteFunc(v.Indicators, func(x string) bool { return strings.EqualFold(x, ind) })
	}
}

// Authorize returns the key for token if it is live and allows scope on
// viewID ("" for any view the key belongs to).
func (s *Store) Authorize(token string, need Scope, viewID string) (Key, error) {
	if token == "" {
		return Key{}, ErrUnauthorized
	}
	h := hashToken(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.keys {
		if !sameHash(k.Hash, h) {
			continue
		}
		if k.Revoked || s.now().Unix() >= k.Expires {
			return Key{}, ErrUnauthorized
		}
		if viewID != "" && k.ViewID != viewID {
			return Key{}, ErrForbidden
		}
		if k.Scope < need {
			return *k, ErrForbidden
		}
		return *k, nil
	}
	return Key{}, ErrUnauthorized
}

// CreateKey issues an agent key for a view; only its owner may.
func (s *Store) CreateKey(viewID, ownerToken, label string, scope Scope, ttl time.Duration) (token string, k Key, err error) {
	if scope < ScopeRead || scope > ScopeControl {
		return "", Key{}, ErrInvalid
	}
	if ttl <= 0 || ttl > 24*time.Hour {
		ttl = defaultKeyHours * time.Hour
	}
	label = cleanText(label, 32)
	if label == "" {
		label = "Agent"
	}
	s.mu.Lock()
	vs, ok := s.views[viewID]
	if !ok {
		s.mu.Unlock()
		return "", Key{}, ErrNotFound
	}
	if !sameHash(vs.Owner, hashToken(ownerToken)) {
		s.mu.Unlock()
		return "", Key{}, ErrNotOwner
	}
	n := 0
	for _, k := range s.keys {
		if k.ViewID == viewID {
			n++
		}
	}
	if n >= maxKeysPerView {
		s.mu.Unlock()
		return "", Key{}, ErrInvalid
	}
	token = NewToken("ck_")
	now := s.now()
	k = Key{ID: NewToken("k_")[:12], ViewID: viewID, Scope: scope, Label: label, Created: now.Unix(),
		Expires: now.Add(ttl).Unix(), Hash: hashToken(token)}
	s.keys[k.ID] = &k
	keys := s.keysOf(viewID)
	for _, l := range s.listenersOf(viewID) {
		l.KeysChanged(viewID, keys)
	}
	s.mu.Unlock()
	return token, k, nil
}

// Revoke kills a key at once; its annotations stay attributed (§4.8).
func (s *Store) Revoke(viewID, ownerToken, keyID string) error {
	s.mu.Lock()
	vs, ok := s.views[viewID]
	k, kok := s.keys[keyID]
	switch {
	case !ok || !kok || k.ViewID != viewID:
		s.mu.Unlock()
		return ErrNotFound
	case !sameHash(vs.Owner, hashToken(ownerToken)):
		s.mu.Unlock()
		return ErrNotOwner
	}
	k.Revoked = true
	keys := s.keysOf(viewID)
	for _, l := range s.listenersOf(viewID) {
		l.KeysChanged(viewID, keys)
	}
	s.mu.Unlock()
	return nil
}

// KeyLive reports whether a key exists, is not revoked and has not expired.
// Watches of a dead key stop (review 2026-12-13).
func (s *Store) KeyLive(keyID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.keys[keyID]
	return ok && !k.Revoked && s.now().Unix() < k.Expires
}

// Keys lists the keys of a view for its owner.
func (s *Store) Keys(viewID string) []KeyInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keysOf(viewID)
}

func (s *Store) keysOf(viewID string) []KeyInfo {
	out := []KeyInfo{}
	for _, k := range s.keys {
		if k.ViewID == viewID {
			out = append(out, k.info())
		}
	}
	slices.SortFunc(out, func(a, b KeyInfo) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// AgentPatch applies a Control action ("show me") by an agent, keeping the
// previous state for Undo.
func (s *Store) AgentPatch(viewID string, by Author, p Patch, tool, summary, reason string) (View, Activity, error) {
	s.mu.Lock()
	vs, ok := s.views[viewID]
	if !ok {
		s.mu.Unlock()
		return View{}, Activity{}, ErrNotFound
	}
	prev := clone(vs.View)
	p.Indicators = nil // agents add and remove only
	p.apply(&vs.View)
	cur := vs.View
	snap := snapshot{View: prev}
	if cur.Symbol != prev.Symbol {
		snap.Changed = append(snap.Changed, "symbol")
	}
	if cur.TF != prev.TF {
		snap.Changed = append(snap.Changed, "tf")
	}
	if cur.Mode != prev.Mode {
		snap.Changed = append(snap.Changed, "mode")
	}
	if cur.Range != prev.Range {
		snap.Changed = append(snap.Changed, "range")
	}
	if cur.Follow != prev.Follow {
		snap.Changed = append(snap.Changed, "follow")
	}
	for _, x := range cur.Indicators {
		if !slices.Contains(prev.Indicators, x) {
			snap.Added = append(snap.Added, x)
		}
	}
	for _, x := range prev.Indicators {
		if !slices.Contains(cur.Indicators, x) {
			snap.Removed = append(snap.Removed, x)
		}
	}
	vs.View.Rev++
	vs.touch(s.now())
	a := s.addActivity(vs, Activity{Agent: by, Tool: tool, Summary: summary, Reason: cleanText(reason, maxReason), Undoable: true})
	snap.ActivityID = a.ID
	vs.History = append(vs.History, snap)
	if len(vs.History) > maxHistory {
		vs.History = vs.History[len(vs.History)-maxHistory:]
	}
	v := clone(vs.View)
	s.notify(s.listenersOf(viewID), v, by, a)
	s.mu.Unlock()
	return v, a, nil
}

// Undo restores the view as it was before an agent's Control action. The
// human's own later changes to other fields are not touched: only the fields
// that action changed are restored.
func (s *Store) Undo(viewID, ownerToken, activityID string) (View, error) {
	s.mu.Lock()
	vs, ok := s.views[viewID]
	if !ok {
		s.mu.Unlock()
		return View{}, ErrNotFound
	}
	if !sameHash(vs.Owner, hashToken(ownerToken)) {
		s.mu.Unlock()
		return View{}, ErrNotOwner
	}
	idx := slices.IndexFunc(vs.History, func(h snapshot) bool { return h.ActivityID == activityID })
	if idx < 0 {
		s.mu.Unlock()
		return View{}, ErrNotFound
	}
	h := vs.History[idx]
	vs.History = slices.Delete(vs.History, idx, idx+1)
	prev := h.View
	cur := &vs.View
	changed := h.Changed
	if changed == nil && h.Added == nil && h.Removed == nil {
		// Saved before the change record existed: restore everything.
		changed = []string{"symbol", "tf", "mode", "range", "follow"}
		cur.Indicators = slices.Clone(prev.Indicators)
	}
	for _, f := range changed {
		switch f {
		case "symbol":
			cur.Symbol = prev.Symbol
		case "tf":
			cur.TF = prev.TF
		case "mode":
			cur.Mode = prev.Mode
		case "range":
			cur.Range = prev.Range
		case "follow":
			cur.Follow = prev.Follow
		}
	}
	cur.Indicators = slices.DeleteFunc(cur.Indicators, func(x string) bool { return slices.Contains(h.Added, x) })
	for _, x := range h.Removed {
		if !slices.Contains(cur.Indicators, x) {
			cur.Indicators = append(cur.Indicators, x)
		}
	}
	cur.Rev++
	vs.touch(s.now())
	var undone Activity
	for i := range vs.Activity {
		if vs.Activity[i].ID == activityID {
			vs.Activity[i].Undone = true
			undone = vs.Activity[i]
		}
	}
	v := clone(vs.View)
	human := Author{Kind: "human", Name: "you"}
	for _, l := range s.listenersOf(viewID) {
		l.ViewChanged(v, human)
		if undone.ID != "" {
			l.ActivityAdded(undone)
		}
	}
	s.mu.Unlock()
	return v, nil
}

// Annotate adds an agent's (or the human's) mark.
func (s *Store) Annotate(viewID string, by Author, a Annotation) (Annotation, Activity, error) {
	a.Label = cleanText(a.Label, maxLabel)
	a.Reason = cleanText(a.Reason, maxReason)
	if err := validAnnotation(a); err != nil {
		return Annotation{}, Activity{}, err
	}
	s.mu.Lock()
	vs, ok := s.views[viewID]
	if !ok {
		s.mu.Unlock()
		return Annotation{}, Activity{}, ErrNotFound
	}
	if len(vs.View.Annotations) >= maxAnnotations {
		s.mu.Unlock()
		return Annotation{}, Activity{}, errors.New("too many annotations on this view (50)")
	}
	a.ID = NewToken("a_")[:12]
	a.Author = by
	a.Created = s.now().Unix()
	vs.View.Annotations = append(vs.View.Annotations, a)
	vs.View.Rev++
	vs.touch(s.now())
	act := s.addActivity(vs, Activity{Agent: by, Tool: "annotate_view", Summary: describeAnnotation(a), Reason: a.Reason, Annotation: a.ID})
	v := clone(vs.View)
	s.notify(s.listenersOf(viewID), v, by, act)
	s.mu.Unlock()
	return a, act, nil
}

// ClearAnnotations removes the caller's own annotations (all, or ids).
func (s *Store) ClearAnnotations(viewID string, by Author, ids []string) (int, error) {
	s.mu.Lock()
	vs, ok := s.views[viewID]
	if !ok {
		s.mu.Unlock()
		return 0, ErrNotFound
	}
	before := len(vs.View.Annotations)
	vs.View.Annotations = slices.DeleteFunc(vs.View.Annotations, func(a Annotation) bool {
		mine := a.Author.Kind == by.Kind && a.Author.KeyID == by.KeyID && !a.Kept
		return mine && (len(ids) == 0 || slices.Contains(ids, a.ID))
	})
	n := before - len(vs.View.Annotations)
	vs.View.Rev++
	act := s.addActivity(vs, Activity{Agent: by, Tool: "clear_annotations", Summary: plural(n, "annotation") + " removed"})
	v := clone(vs.View)
	s.notify(s.listenersOf(viewID), v, by, act)
	s.mu.Unlock()
	return n, nil
}

// Decide keeps (the human takes it over) or dismisses an agent's annotation.
func (s *Store) Decide(viewID, ownerToken, annotationID string, keep bool) (View, error) {
	s.mu.Lock()
	vs, ok := s.views[viewID]
	if !ok {
		s.mu.Unlock()
		return View{}, ErrNotFound
	}
	if !sameHash(vs.Owner, hashToken(ownerToken)) {
		s.mu.Unlock()
		return View{}, ErrNotOwner
	}
	i := slices.IndexFunc(vs.View.Annotations, func(a Annotation) bool { return a.ID == annotationID })
	if i < 0 {
		s.mu.Unlock()
		return View{}, ErrNotFound
	}
	if keep {
		vs.View.Annotations[i].Kept = true
	} else {
		vs.View.Annotations = slices.Delete(vs.View.Annotations, i, i+1)
	}
	vs.View.Rev++
	v := clone(vs.View)
	for _, l := range s.listenersOf(viewID) {
		l.ViewChanged(v, Author{Kind: "human", Name: "you"})
	}
	s.mu.Unlock()
	return v, nil
}

// Record logs a read (describe_view, get_snapshot): the panel row and the
// reading band.
func (s *Store) Record(viewID string, by Author, tool, summary string, read *Range) Activity {
	s.mu.Lock()
	vs, ok := s.views[viewID]
	if !ok {
		s.mu.Unlock()
		return Activity{}
	}
	a := s.addActivity(vs, Activity{Agent: by, Tool: tool, Summary: summary, Read: read})
	for _, l := range s.listenersOf(viewID) {
		l.ActivityAdded(a)
	}
	s.mu.Unlock()
	return a
}

// Activity returns the latest entries of a view, newest last.
func (s *Store) Activity(viewID string, n int) []Activity {
	s.mu.Lock()
	defer s.mu.Unlock()
	vs, ok := s.views[viewID]
	if !ok {
		return nil
	}
	from := max(0, len(vs.Activity)-n)
	return append([]Activity{}, vs.Activity[from:]...)
}

func (s *Store) addActivity(vs *viewState, a Activity) Activity {
	a.ID = NewToken("act_")[:16]
	a.Summary = cleanText(a.Summary, maxReason) // may hold untrusted text
	a.At = s.now().UnixMilli()
	a.ViewID = vs.View.ID
	vs.Activity = append(vs.Activity, a)
	if len(vs.Activity) > maxActivity {
		vs.Activity = vs.Activity[len(vs.Activity)-maxActivity:]
	}
	return a
}

// Listen subscribes l to a view; the returned func unsubscribes.
func (s *Store) Listen(viewID string, l Listener) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.listeners[viewID]
	if m == nil {
		m = map[Listener]struct{}{}
		s.listeners[viewID] = m
	}
	m[l] = struct{}{}
	if vs, ok := s.views[viewID]; ok {
		vs.touch(s.now())
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.listeners[viewID], l)
	}
}

func (s *Store) listenersOf(viewID string) []Listener {
	var out []Listener
	for l := range s.listeners[viewID] {
		out = append(out, l)
	}
	return out
}

func (s *Store) notify(ls []Listener, v View, by Author, a Activity) {
	for _, l := range ls {
		l.ViewChanged(v, by)
		l.ActivityAdded(a)
	}
}

func clone(v View) View {
	v.Indicators = slices.Clone(v.Indicators)
	v.Annotations = slices.Clone(v.Annotations)
	if v.Indicators == nil {
		v.Indicators = []string{}
	}
	if v.Annotations == nil {
		v.Annotations = []Annotation{}
	}
	return v
}

// cleanText keeps text plain: no control characters, collapsed spaces,
// at most n runes.
func cleanText(s string, n int) string {
	out := make([]rune, 0, n)
	space := false
	for _, r := range strings.TrimSpace(s) {
		if len(out) >= n {
			break
		}
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			if !space {
				out = append(out, ' ')
			}
			space = true
			continue
		}
		space = false
		out = append(out, r)
	}
	return strings.TrimSpace(string(out))
}

func validAnnotation(a Annotation) error {
	bad := func(msg string) error { return errors.New("invalid annotation: " + msg) }
	if a.Label == "" {
		return bad("label is required")
	}
	switch a.Type {
	case "level":
		if a.Price == nil {
			return bad("a level needs price")
		}
	case "marker", "note":
		if a.Price == nil || a.T == nil {
			return bad("a marker or note needs price and t")
		}
	case "zone":
		if a.PriceFrom == nil || a.PriceTo == nil {
			return bad("a zone needs price_from and price_to")
		}
	case "trend_line":
		if len(a.Points) != 2 {
			return bad("a trend line needs exactly two points")
		}
	default:
		return bad("type must be level, trend_line, zone, marker or note")
	}
	return nil
}

func describeAnnotation(a Annotation) string {
	switch a.Type {
	case "level":
		return a.Label
	case "zone":
		return "zone " + a.Label
	case "trend_line":
		return "trend line " + a.Label
	default:
		return a.Type + " " + a.Label
	}
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return itoa(n) + " " + w + "s"
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// state is the persisted form (plan D13).
type state struct {
	Views []*viewState `json:"views"`
	Keys  []*Key       `json:"keys"`
}

// Save writes the store to path atomically.
func (s *Store) Save(path string) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	st := state{}
	for _, v := range s.views {
		st.Views = append(st.Views, v)
	}
	for _, k := range s.keys {
		st.Keys = append(st.Keys, k)
	}
	data, err := json.Marshal(st)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load reads a store saved by Save. A missing file is an empty store.
func (s *Store) Load(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st state
	if err := json.Unmarshal(data, &st); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range st.Views {
		v.View = clone(v.View)
		s.views[v.View.ID] = v
	}
	for _, k := range st.Keys {
		s.keys[k.ID] = k
	}
	return nil
}
