package tuie2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
)

// The space surfaces a person sees: the rail's space headers and their fold,
// the go-to picker's space tags and its space: filter, and the dock's
// "space > session" label. Every claim is read off a real client's screen, and
// every screen it reads is saved under artifactDir.

// spaceUIRail is the rail config these tests draw with: open from the start,
// at the width railLine reads.
const spaceUIRail = "[appearance.sidebar]\nenabled = true\nwidth = 28\n"

// spaceUINoRail keeps the rail shut, for the go-to and dock tests, whose
// rows would otherwise be matched in the rail too.
const spaceUINoRail = "[appearance.sidebar]\nenabled = false\n"

// spaceUIFixture makes four detached sessions in a fresh daemon: e2e-loose in
// no space, made first, then e2e-b1 in beta and e2e-a1 and e2e-a2 in alpha.
// With spaced false the same four sessions are made in no space at all.
//
// The order is the point. The ungrouped session is made first, so a surface
// that shows it last is grouping, not echoing the daemon's order; and beta's
// session is made before alpha's, so the spaces come in their first member's
// order rather than sorted.
func spaceUIFixture(t *testing.T, base string, spaced bool) {
	t.Helper()
	killDaemon(t, base)
	sessions := []struct{ name, space string }{
		{"e2e-loose", ""}, {"e2e-b1", "beta"}, {"e2e-a1", "alpha"}, {"e2e-a2", "alpha"},
	}
	for _, s := range sessions {
		args := []string{"new", s.name, "--detach"}
		if spaced && s.space != "" {
			args = append(args, "--space", s.space)
		}
		if out, err := tuiosCLI(t, base, args...); err != nil {
			t.Fatalf("create %s: %v: %s", s.name, err, out)
		}
	}
}

// attachSpaceUI attaches a client to session and waits for its first pane.
// env is layered over the harness's, for a client at another colour depth.
func attachSpaceUI(t *testing.T, base, session string, cols, rows int, env ...string) *tuitest.Terminal {
	t.Helper()
	term := startIn(t, base, startOpts{cols: cols, rows: rows, args: []string{"attach", session}, env: env})
	if err := term.WaitFor(func(s tuitest.Screen) bool { return countWindows(s) == 1 }, bootTimeout); err != nil {
		t.Fatalf("the client never attached to %s: %v\n%s", session, err, term.Snapshot())
	}
	clientShows(t, base, session)
	return term
}

// setSpace files session under space through the daemon verb, "" for none.
func setSpace(t *testing.T, base, session, space string) {
	t.Helper()
	params, _ := json.Marshal(map[string]string{"session": session, "space": space})
	if out, err := tuiosCLI(t, base, "call", "set-session-space", string(params)); err != nil {
		t.Fatalf("set-session-space %s %q: %v: %s", session, space, err, out)
	}
}

// strictlyIncreasing reports whether every row is drawn and each is below the
// one before it.
func strictlyIncreasing(rows []int) bool {
	for i, r := range rows {
		if r < 0 || (i > 0 && r <= rows[i-1]) {
			return false
		}
	}
	return true
}

// waitSpaceUIRail waits for every needle on the rail and for the frame to settle.
func waitSpaceUIRail(t *testing.T, term *tuitest.Terminal, what string, needles ...string) tuitest.Screen {
	t.Helper()
	if err := term.WaitFor(func(s tuitest.Screen) bool {
		for _, n := range needles {
			if railRowOf(s, n) < 0 {
				return false
			}
		}
		return true
	}, uiTimeout); err != nil {
		t.Fatalf("%s: the rail never drew %v: %v\n%s", what, needles, err, term.Snapshot())
	}
	_ = term.WaitStable(2 * time.Second)
	return term.Screen()
}

// sidebarState reads the client's sidebar.json.
func sidebarState(t *testing.T, base string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(xdgDir(base, "XDG_STATE_HOME"), "tuios", "sidebar.json"))
	if err != nil {
		t.Fatalf("read sidebar.json: %v", err)
	}
	var st map[string]any
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatalf("sidebar.json is not JSON: %v\n%s", err, data)
	}
	return st
}

// TestSpaceRailHeadersFoldAndPersist: the rail draws a heading per space over
// its sessions, the spaces in name order and the session in no space after
// them all; each heading carries a fold mark; a click folds a space and leaves
// its count; the fold is in sidebar.json under its own key and is still there
// after a reattach.
//
// TestSpaceRailHeadings (space_rail_test.go) covers how a heading is drawn and
// that the cursor passes over it. This test covers the fold the local stack
// adds on top.
//
// How it could pass wrongly, and what stops it:
//   - the names appear but ungrouped (the daemon's order): e2e-loose is made
//     first and must be drawn last, and alpha's heading must sit above beta's.
//   - a heading mistaken for a session in no space at the same indent: each
//     heading must carry the open fold mark, and e2e-loose must not.
//   - the fold hiding the rows for this client only: the client is detached
//     and a new one attached, and the space must come back folded.
//   - the fold stored as a repository fold (a collision with a repository of
//     the same name): sidebar.json must carry spaces_collapsed and no
//     repos_collapsed.
//
// NEGATIVE CONTROLS (e2e/tui/NEGATIVE_CONTROLS.md, "Space UI").
func TestSpaceRailHeadersFoldAndPersist(t *testing.T) {
	base := t.TempDir()
	dir := artifactDir(t)
	writeConfig(t, base, spaceUIRail)
	spaceUIFixture(t, base, true)

	term := attachSpaceUI(t, base, "e2e-a1", 120, 40)
	s := waitSpaceUIRail(t, term, "the grouped rail", "beta", "alpha", "e2e-b1", "e2e-a1", "e2e-a2", "e2e-loose")
	saveArtifact(t, term, dir, "rail-grouped")

	order := spaceRailRows(s, "alpha", "e2e-a1", "e2e-a2", "beta", "e2e-b1", "e2e-loose")
	if !strictlyIncreasing(order) {
		t.Fatalf("ASSERTION: the rail rows alpha, e2e-a1, e2e-a2, beta, e2e-b1, e2e-loose are on %v, want that order top to bottom\n%s", order, term.Snapshot())
	}
	alphaCol := nameColOf(s, order[0], "alpha")
	betaCol := nameColOf(s, order[3], "beta")
	if alphaCol < 0 || betaCol != alphaCol {
		t.Fatalf("ASSERTION: the space headings start on columns %d and %d, want one column\n%s", alphaCol, betaCol, term.Snapshot())
	}
	// The fold mark is what says a heading can be folded, and it tells a
	// space's heading from a session in no space at the same indent.
	for _, name := range []string{"beta", "alpha"} {
		if mark := spaceFoldMark(s, name); mark != "▾" {
			t.Fatalf("ASSERTION: the open %s heading carries %q before its name, want the open fold mark ▾\n%s", name, mark, term.Snapshot())
		}
	}
	if mark := spaceFoldMark(s, "e2e-loose"); mark == "▾" || mark == "▸" {
		t.Fatalf("ASSERTION: e2e-loose, a session in no space, carries the fold mark %q, like a heading\n%s", mark, term.Snapshot())
	}
	for _, i := range []int{1, 2, 4} {
		name := []string{"alpha", "e2e-a1", "e2e-a2", "beta", "e2e-b1"}[i]
		if col := nameColOf(s, order[i], name); col != alphaCol+2 {
			t.Fatalf("ASSERTION: %s starts on column %d, want %d, two in from its space's heading\n%s", name, col, alphaCol+2, term.Snapshot())
		}
	}
	if col := nameColOf(s, order[5], "e2e-loose"); col != alphaCol {
		t.Fatalf("ASSERTION: e2e-loose, in no space, starts on column %d, want the headings' column %d\n%s", col, alphaCol, term.Snapshot())
	}
	// Every session has one window, so the rail's window-count column is off,
	// as it is with no spaces. A heading's member count must not turn it on.
	if line := strings.TrimRight(strings.TrimSuffix(strings.TrimRight(railLine(s, order[5]), " "), "│"), " "); !strings.HasSuffix(line, "e2e-loose") {
		t.Fatalf("ASSERTION: the e2e-loose row carries a figure after its name, %q: a heading's count turned the window counts on\n%s", line, term.Snapshot())
	}

	// A click on beta's header folds it: its session goes, and the header
	// says how many it holds.
	col, row := findOnScreen(t, term, "beta")
	mouseClick(t, term, col, row, tuitest.MouseLeft, 0)
	if err := term.WaitFor(func(s tuitest.Screen) bool {
		r := railRowOf(s, "beta")
		return railRowOf(s, "e2e-b1") < 0 && r >= 0 && strings.Contains(strings.TrimSpace(railLine(s, r)), "1") &&
			railRowOf(s, "e2e-a1") >= 0
	}, uiTimeout); err != nil {
		t.Fatalf("ASSERTION: the click did not fold beta into a header carrying its count: %v\n%s", err, term.Snapshot())
	}
	saveArtifact(t, term, dir, "rail-beta-folded")
	if s := term.Screen(); spaceFoldMark(s, "beta") != "▸" || spaceFoldMark(s, "alpha") != "▾" {
		t.Fatalf("ASSERTION: after folding beta the marks are beta %q and alpha %q, want ▸ and ▾\n%s",
			spaceFoldMark(s, "beta"), spaceFoldMark(s, "alpha"), term.Snapshot())
	}

	st := sidebarState(t, base)
	got, _ := st["spaces_collapsed"].([]any)
	if len(got) != 1 || got[0] != "beta" {
		t.Fatalf("ASSERTION: sidebar.json spaces_collapsed is %v, want [beta]", st["spaces_collapsed"])
	}
	if _, ok := st["repos_collapsed"]; ok {
		t.Fatalf("ASSERTION: folding a space wrote repos_collapsed %v", st["repos_collapsed"])
	}

	// Detach, and attach a new client: the fold is still there. The new client
	// runs at 16 colours, where a heading has no ground or ink of its own to
	// lean on, and it still has to read as a heading: the rule out to the
	// spine, with its sessions stepped in under it.
	if err := term.SendKeys(tuitest.Ctrl('b'), "d"); err != nil {
		t.Fatalf("detach: %v", err)
	}
	waitExit(t, term, "after the detach")
	again := attachSpaceUI(t, base, "e2e-a1", 120, 40, "TERM=xterm", "COLORTERM=")
	s = waitSpaceUIRail(t, again, "the reattached rail", "beta", "alpha", "e2e-a1", "e2e-loose")
	saveArtifact(t, again, dir, "rail-reattached-16-colours")
	if railRowOf(s, "e2e-b1") >= 0 {
		t.Fatalf("ASSERTION: beta came back open after a reattach\n%s", again.Snapshot())
	}
	for _, name := range []string{"beta", "alpha"} {
		row := railRowOf(s, name)
		if !railRuledFrom(s, row, nameColOf(s, row, name)+len(name)) {
			t.Fatalf("ASSERTION: at 16 colours the %s heading has no rule after its name\n%s", name, again.Snapshot())
		}
	}
	if a, h := nameColOf(s, railRowOf(s, "e2e-a1"), "e2e-a1"), nameColOf(s, railRowOf(s, "alpha"), "alpha"); a != h+2 {
		t.Fatalf("ASSERTION: at 16 colours e2e-a1 starts on column %d, want %d\n%s", a, h+2, again.Snapshot())
	}
	alive(t, again, "after reattaching to a folded space")
}

// spaceFoldMark is the mark drawn nearest left of a rail row's name: the fold
// mark on a space's header, a session's glyph on a session row, or "" when the
// name is not on the rail.
func spaceFoldMark(s tuitest.Screen, name string) string {
	row := railRowOf(s, name)
	col := nameColOf(s, row, name)
	if col < 0 {
		return ""
	}
	runes := []rune(railLine(s, row))
	for i := col - 1; i >= 0; i-- {
		if runes[i] != ' ' {
			return string(runes[i])
		}
	}
	return ""
}

// gotoSpaceSessionRow is the screen row of the go-to picker's row for a
// session, or -1. A session in a space carries its tag after the name, and one
// in no space carries none, so a tag the picker drops or adds is a row that is
// not found.
func gotoSpaceSessionRow(s tuitest.Screen, name, space string) int {
	label := name + " "
	if space != "" {
		label = name + " [space: " + space + "]"
	}
	want := gotoRowText("session", label)
	_, rows := s.Size()
	for r := 0; r < rows; r++ {
		if strings.Contains(s.Line(r), want) {
			return r
		}
	}
	return -1
}

// spaceUISpaces is the space the fixture files each session under.
var spaceUISpaces = map[string]string{"e2e-loose": "", "e2e-b1": "beta", "e2e-a1": "alpha", "e2e-a2": "alpha"}

// gotoSpaceSessions is the fixture's sessions the go-to picker lists, each with
// the space tag the fixture gave it (none at all when spaced is false), top to
// bottom.
func gotoSpaceSessions(s tuitest.Screen, spaced bool) []string {
	space := func(name string) string {
		if !spaced {
			return ""
		}
		return spaceUISpaces[name]
	}
	var out []string
	for _, name := range []string{"e2e-loose", "e2e-b1", "e2e-a1", "e2e-a2"} {
		if gotoSpaceSessionRow(s, name, space(name)) >= 0 {
			out = append(out, name)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		return gotoSpaceSessionRow(s, a, space(a)) - gotoSpaceSessionRow(s, b, space(b))
	})
	return out
}

// TestSpaceGotoTagsAndNarrows: the session key of the go-to picker (the
// leader and S, which opens it on "# ") tags every session row with its space
// and none in no space; "space:NAME" narrows to one space, a name after it
// puts that session first, and Enter on it switches to it; plain typing still
// filters by name.
//
// How it could pass wrongly, and what stops it:
//   - a tag on the wrong session, or one on the session in no space: each row
//     is read with the exact tag its session must carry, so a wrong or extra
//     tag is a row that is not found and the four are never listed.
//   - "space:alpha" matched as plain text (no session is called that, so the
//     list would be empty, or every row would stay): exactly alpha's two must
//     show.
//   - Enter making a session named after the query: the client must land on
//     e2e-a2, read from the daemon.
//
// Not covered, because the go-to picker does not do it: headings with member
// counts, and the sessions listed under their space in the rail's order. The
// picker lists sessions in the daemon's order, tagged.
//
// NEGATIVE CONTROLS (e2e/tui/NEGATIVE_CONTROLS.md, "Space UI").
func TestSpaceGotoTagsAndNarrows(t *testing.T) {
	base := t.TempDir()
	dir := artifactDir(t)
	writeConfig(t, base, spaceUINoRail)
	spaceUIFixture(t, base, true)

	term := attachSpaceUI(t, base, "e2e-a1", 120, 40)
	windowManagementMode(t, term)
	sendKeys(t, term, tuitest.Ctrl('b'), "S")
	if err := term.WaitFor(func(s tuitest.Screen) bool {
		return len(gotoSpaceSessions(s, true)) == 4
	}, uiTimeout); err != nil {
		t.Fatalf("ASSERTION: go-to never listed the four sessions, each tagged with its space: %v\n%s", err, term.Snapshot())
	}
	_ = term.WaitStable(2 * time.Second)
	saveArtifact(t, term, dir, "goto-tagged")

	sendKeys(t, term, "space:alpha")
	if err := term.WaitFor(func(s tuitest.Screen) bool {
		return slices.Equal(gotoSpaceSessions(s, true), []string{"e2e-a1", "e2e-a2"})
	}, uiTimeout); err != nil {
		t.Fatalf("ASSERTION: space:alpha did not narrow go-to to alpha's two sessions: %v\n%s", err, term.Snapshot())
	}
	saveArtifact(t, term, dir, "goto-alpha")

	// The name part is fuzzy, so e2e-a1 can stay below e2e-a2; what holds is
	// that the space term still narrows and that e2e-a2 is first, where the
	// cursor is.
	sendKeys(t, term, " e2e-a2")
	if err := term.WaitFor(func(s tuitest.Screen) bool {
		got := gotoSpaceSessions(s, true)
		return len(got) > 0 && got[0] == "e2e-a2" && !slices.Contains(got, "e2e-b1") && !slices.Contains(got, "e2e-loose")
	}, uiTimeout); err != nil {
		t.Fatalf("ASSERTION: space:alpha e2e-a2 did not put e2e-a2 first among alpha's sessions: %v\n%s", err, term.Snapshot())
	}
	saveArtifact(t, term, dir, "goto-alpha-a2")
	sendKeys(t, term, tuitest.Enter)
	clientShows(t, base, "e2e-a2")
	if err := term.WaitForText("alpha > e2e-a2", uiTimeout); err != nil {
		t.Fatalf("ASSERTION: after Enter the dock does not say alpha > e2e-a2: %v\n%s", err, term.Snapshot())
	}

	// Plain typing is the filter it always was.
	sendKeys(t, term, tuitest.Ctrl('b'), "S")
	if err := term.WaitForText("Go to", uiTimeout); err != nil {
		t.Fatalf("go-to did not open again: %v\n%s", err, term.Snapshot())
	}
	sendKeys(t, term, "loose")
	if err := term.WaitFor(func(s tuitest.Screen) bool {
		return slices.Equal(gotoSpaceSessions(s, true), []string{"e2e-loose"})
	}, uiTimeout); err != nil {
		t.Fatalf("ASSERTION: plain typing did not filter to e2e-loose: %v\n%s", err, term.Snapshot())
	}
	saveArtifact(t, term, dir, "goto-plain")
	sendKeys(t, term, tuitest.Enter)
	clientShows(t, base, "e2e-loose")
	alive(t, term, "after switching through go-to")
}

// spaceDockLeft is a dock config whose left list puts a probe cell straight
// after where the space label goes, with the label listed or not. The probe's
// column is what shows whether an empty label took any room: the default list
// ends the left block in a space the layout absorbs, so a stray padding cell
// there moves nothing a person can see, and nothing a test can read either.
func spaceDockLeft(withSpace bool) string {
	left := "'mode', 'workspaces', 'trail', 'custom/probe', 'tape'"
	if withSpace {
		left = "'mode', 'workspaces', 'trail', 'space', 'custom/probe', 'tape'"
	}
	return spaceUINoRail + "[dock]\nleft = [" + left + "]\n" +
		"[dock.custom.probe]\ncommand = \"printf PROBE\"\nrefresh = 'once'\n"
}

// waitProbe waits for the dock's probe cell and for the frame to settle.
func waitProbe(t *testing.T, term *tuitest.Terminal, what string) {
	t.Helper()
	if err := term.WaitFor(func(s tuitest.Screen) bool { return strings.Contains(dockRow(s), "PROBE") }, uiTimeout); err != nil {
		t.Fatalf("%s: the dock never drew the probe cell: %v\n%s", what, err, term.Snapshot())
	}
	_ = term.WaitStable(2 * time.Second)
}

// TestSpaceDockLabel: the dock says "space > session" for a session in a space
// and nothing for one in none, and taking the session out of its space puts
// the dock back exactly as it was, cell for cell.
//
// How it could pass wrongly, and what stops it:
//   - a label drawn whatever the space: the dock row of a session in no space
//     must not carry " > ".
//   - an empty component that still pads or separates: the dock row of a
//     session in no space must be the row of a dock that does not list the
//     component at all, with a probe cell right after it to show any column
//     it took; and after the space is cleared the whole screen must equal the
//     one before it was set.
//
// NEGATIVE CONTROLS (e2e/tui/NEGATIVE_CONTROLS.md, "Space UI").
func TestSpaceDockLabel(t *testing.T) {
	dir := artifactDir(t)

	refBase := t.TempDir()
	writeConfig(t, refBase, spaceDockLeft(false))
	spaceUIFixture(t, refBase, false)
	ref := attachSpaceUI(t, refBase, "e2e-a1", 120, 40)
	waitProbe(t, ref, "the dock without the space component")
	refDock := dockRow(ref.Screen())
	saveArtifact(t, ref, dir, "dock-unlisted")

	base := t.TempDir()
	writeConfig(t, base, spaceDockLeft(true))
	spaceUIFixture(t, base, false)
	term := attachSpaceUI(t, base, "e2e-a1", 120, 40)
	waitProbe(t, term, "the dock with the space component")
	before := term.Snapshot()
	beforeDock := dockRow(term.Screen())
	saveArtifact(t, term, dir, "dock-no-space")
	if strings.Contains(beforeDock, " > ") {
		t.Fatalf("ASSERTION: the dock carries a space label for a session in no space: %q", beforeDock)
	}
	if beforeDock != refDock {
		t.Fatalf("ASSERTION: with the session in no space, listing the space component changed the dock\nunlisted: %q\nlisted:   %q", refDock, beforeDock)
	}

	setSpace(t, base, "e2e-a1", "alpha")
	if err := term.WaitFor(func(s tuitest.Screen) bool {
		row := dockRow(s)
		label := strings.Index(row, " alpha > e2e-a1 ")
		return label >= 0 && label < strings.Index(row, "PROBE")
	}, uiTimeout); err != nil {
		t.Fatalf("ASSERTION: the dock never said alpha > e2e-a1 where the list puts it, before the probe: %v\n%s", err, term.Snapshot())
	}
	saveArtifact(t, term, dir, "dock-in-space")

	setSpace(t, base, "e2e-a1", "")
	if err := term.WaitFor(func(s tuitest.Screen) bool {
		return !strings.Contains(dockRow(s), "alpha")
	}, uiTimeout); err != nil {
		t.Fatalf("ASSERTION: the label stayed after the session left its space: %v\n%s", err, term.Snapshot())
	}
	_ = term.WaitStable(2 * time.Second)
	saveArtifact(t, term, dir, "dock-space-cleared")
	if after := term.Snapshot(); after != before {
		t.Fatalf("ASSERTION: the screen after leaving the space differs from the one before it\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// dockMessageShown reports whether a dock row carries a message block, found
// by the cap that opens it: two, four or six eighths of a cell, by severity.
func dockMessageShown(row string) bool {
	return strings.ContainsAny(row, "▎▌▊")
}

// TestSpaceDockLabelNarrow: on a bar too narrow for the whole label the space
// is cut and the session name kept; on one too narrow for the session name the
// label is not drawn at all, and the dock is the dock of a session in no space.
//
// How it could pass wrongly, and what stops it:
//   - the session name cut instead of the space: the full name must be on the
//     row, after a cut space.
//   - a partial label on the narrowest bar: the dock row there must equal the
//     row the same client draws once the space is cleared.
//
// NEGATIVE CONTROLS (e2e/tui/NEGATIVE_CONTROLS.md, "Space UI").
func TestSpaceDockLabelNarrow(t *testing.T) {
	base := t.TempDir()
	dir := artifactDir(t)
	writeConfig(t, base, spaceUINoRail)
	spaceUIFixture(t, base, false)
	setSpace(t, base, "e2e-a1", "payments-platform")

	term := attachSpaceUI(t, base, "e2e-a1", 100, 30)
	if err := term.WaitFor(func(s tuitest.Screen) bool {
		row := dockRow(s)
		return strings.Contains(row, "payments-p") && strings.Contains(row, " > e2e-a1 ")
	}, uiTimeout); err != nil {
		t.Fatalf("ASSERTION: at 100 columns the dock did not cut the space and keep e2e-a1: %v\n%s", err, term.Snapshot())
	}
	if row := dockRow(term.Screen()); strings.Contains(row, "payments-platform") {
		t.Fatalf("ASSERTION: at 100 columns the space was not cut: %q", row)
	}
	saveArtifact(t, term, dir, "dock-100-cols")

	if err := term.Resize(60, 30); err != nil {
		t.Fatalf("resize: %v", err)
	}
	// The resize puts its own "Session size" message in the dock's right end
	// for two seconds. It is not the label's to answer for, so the row is read
	// once it has gone.
	if err := term.WaitFor(func(s tuitest.Screen) bool {
		w, _ := s.Size()
		row := dockRow(s)
		return w == 60 && !strings.Contains(row, "e2e-a1") && !dockMessageShown(row) && countWindows(s) == 1
	}, uiTimeout); err != nil {
		t.Fatalf("ASSERTION: at 60 columns the dock still drew part of the label: %v\n%s", err, term.Snapshot())
	}
	_ = term.WaitStable(2 * time.Second)
	narrow := dockRow(term.Screen())
	saveArtifact(t, term, dir, "dock-60-cols")

	setSpace(t, base, "e2e-a1", "")
	time.Sleep(time.Second)
	if err := term.WaitFor(func(s tuitest.Screen) bool { return !dockMessageShown(dockRow(s)) }, uiTimeout); err != nil {
		t.Fatalf("a message stayed in the dock after the space was cleared: %v\n%s", err, term.Snapshot())
	}
	_ = term.WaitStable(2 * time.Second)
	saveArtifact(t, term, dir, "dock-60-cols-no-space")
	if plain := dockRow(term.Screen()); plain != narrow {
		t.Fatalf("ASSERTION: at 60 columns the dock of a spaced session differs from a session in no space\nspaced:   %q\nno space: %q", narrow, plain)
	}
}

// spaceUIScreens drives one client through what the invisibility test
// compares: the rail with every session listed, then go-to open on its
// sessions over it. Run once per binary.
func spaceUIScreens(t *testing.T, base, label string) (rail, switcher string) {
	t.Helper()
	dir := artifactDir(t)
	writeConfig(t, base, spaceUIRail)
	spaceUIFixture(t, base, false)
	term := attachSpaceUI(t, base, "e2e-a1", 120, 40)
	waitSpaceUIRail(t, term, label+" rail", "e2e-loose", "e2e-b1", "e2e-a1", "e2e-a2")
	rail = term.Snapshot()
	saveArtifact(t, term, dir, label+"-rail")

	windowManagementMode(t, term)
	sendKeys(t, term, tuitest.Ctrl('b'), "S")
	if err := term.WaitFor(func(s tuitest.Screen) bool { return len(gotoSpaceSessions(s, false)) == 4 }, uiTimeout); err != nil {
		t.Fatalf("%s: go-to never listed the four sessions: %v\n%s", label, err, term.Snapshot())
	}
	_ = term.WaitStable(2 * time.Second)
	switcher = term.Snapshot()
	saveArtifact(t, term, dir, label+"-switcher")
	return rail, switcher
}

// runIdentity is what differs between two runs of one build: a pane's
// generated window ID in its default title, and the run's temporary directory
// in the files section's header. No space code draws either.
var runIdentity = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`Terminal [0-9a-f]{6,}`), "Terminal <id>"},
	{regexp.MustCompile(`…\S*/cwd`), "…<tmp>/cwd"},
}

// maskRunIdentity replaces the run-specific parts of a screen, so two runs of
// one scenario compare equal when they draw the same thing.
func maskRunIdentity(screen string) string {
	for _, r := range runIdentity {
		screen = r.re.ReplaceAllString(screen, r.with)
	}
	return screen
}

// TestSpacesInvisibleWithoutSpaces: with no session in any space, the rail,
// go-to and the dock this build draws are the ones a build without
// spaces draws, screen for screen.
//
// It needs that build, which this suite does not make: name it with
// TUIOS_E2E_BASELINE_BIN (a tuios built from upstream/main, which has no space
// UI).
// Without it the test is skipped and says so.
//
// How it could pass wrongly, and what stops it:
//   - comparing this build against itself: the baseline is a different
//     binary, run against its own daemon.
//   - comparing only that no header is drawn: the whole screen is compared,
//     dock row included, so an indent, a padding cell or a separator that
//     moved fails it. Only a pane's generated ID and the run's temporary path
//     are masked (maskRunIdentity).
//
// NEGATIVE CONTROLS (e2e/tui/NEGATIVE_CONTROLS.md, "Space UI").
func TestSpacesInvisibleWithoutSpaces(t *testing.T) {
	baseline := os.Getenv("TUIOS_E2E_BASELINE_BIN")
	if baseline == "" {
		t.Skip("TUIOS_E2E_BASELINE_BIN is not set: build tuios from upstream/main, which has no space UI, and name it there")
	}
	railNow, switcherNow := spaceUIScreens(t, t.TempDir(), "this-build")

	prev := tuiosBin
	tuiosBin = baseline
	restore := func() { tuiosBin = prev }
	// A fatal step inside must not leave every later test on the baseline.
	defer restore()
	railThen, switcherThen := spaceUIScreens(t, t.TempDir(), "baseline")
	restore()

	railNow, railThen = maskRunIdentity(railNow), maskRunIdentity(railThen)
	switcherNow, switcherThen = maskRunIdentity(switcherNow), maskRunIdentity(switcherThen)
	if railNow != railThen {
		t.Errorf("ASSERTION: with no spaces the rail differs from the baseline's\nthis build:\n%s\nbaseline:\n%s", railNow, railThen)
	}
	if switcherNow != switcherThen {
		t.Errorf("ASSERTION: with no spaces go-to differs from the baseline's\nthis build:\n%s\nbaseline:\n%s", switcherNow, switcherThen)
	}
}
