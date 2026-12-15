package test

import (
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/shikaan/keydex/pkg/kdbx"
	"github.com/shikaan/keydex/tui"
	"github.com/tobischo/gokeepasslib/v3"
	"github.com/tobischo/gokeepasslib/v3/wrappers"
)

const e2eTimeout = 3 * time.Second
const e2eIdleTimeout = time.Hour
const e2ePassword = "test-password"
const ghUser = "ghuser"
const ghPassword = "ghpass123"
const glUser = "gluser"
const glPassword = "glpass123"

// makeTestKdbxFile creates a temp .kdbx file with a known structure:
func makeTestKdbxFile(t *testing.T) (filePath string, password string) {
	t.Helper()
	return makeTestKdbxFileWithEntries(t)
}

// makeTestKdbxFileWithEntries is like makeTestKdbxFile, but appends the extra
// entries to the Coding group
func makeTestKdbxFileWithEntries(t *testing.T, extra ...gokeepasslib.Entry) (filePath string, password string) {
	t.Helper()

	tmpFile, err := os.CreateTemp(t.TempDir(), "keydex-e2e-*.kdbx")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}

	db, err := kdbx.NewFromFile(tmpFile)
	if err != nil {
		t.Fatalf("failed to create database: %v", err)
	}

	if err := db.SetPasswordAndKey(e2ePassword, ""); err != nil {
		t.Fatalf("failed to set password: %v", err)
	}

	rootGroup := db.NewGroup("TestDB")
	codingGroup := db.NewGroup("Coding")

	github := gokeepasslib.NewEntry()
	github.Values = append(github.Values,
		gokeepasslib.ValueData{Key: "Title", Value: gokeepasslib.V{Content: "GitHub"}},
		gokeepasslib.ValueData{Key: "UserName", Value: gokeepasslib.V{Content: ghUser}},
		gokeepasslib.ValueData{Key: "Password", Value: gokeepasslib.V{Content: ghPassword, Protected: wrappers.NewBoolWrapper(true)}},
	)

	gitlab := gokeepasslib.NewEntry()
	gitlab.Values = append(gitlab.Values,
		gokeepasslib.ValueData{Key: "Title", Value: gokeepasslib.V{Content: "GitLab"}},
		gokeepasslib.ValueData{Key: "UserName", Value: gokeepasslib.V{Content: glUser}},
		gokeepasslib.ValueData{Key: "Password", Value: gokeepasslib.V{Content: glPassword, Protected: wrappers.NewBoolWrapper(true)}},
	)

	codingGroup.Entries = append(codingGroup.Entries, github, gitlab)
	codingGroup.Entries = append(codingGroup.Entries, extra...)
	rootGroup.Groups = append(rootGroup.Groups, *codingGroup)
	db.Content.Root.Groups = []gokeepasslib.Group{*rootGroup}

	if err := db.Save(); err != nil {
		t.Fatalf("failed to save database: %v", err)
	}

	return tmpFile.Name(), e2ePassword
}

func openTestDatabase(t *testing.T, filePath, password string) *kdbx.Database {
	t.Helper()
	db, err := kdbx.OpenFromPath(filePath, password, "")
	if err != nil {
		t.Fatalf("failed to open test database: %v", err)
	}
	return db
}

type testScreen struct {
	initOnce sync.Once
	finiOnce sync.Once
	done     chan struct{}
	tcell.SimulationScreen
}

func newTestScreen(t *testing.T) *testScreen {
	t.Helper()
	s := &testScreen{done: make(chan struct{}), SimulationScreen: tcell.NewSimulationScreen("UTF-8")}
	if err := s.Init(); err != nil {
		t.Fatalf("failed to init simulation screen: %v", err)
	}
	s.SetSize(80, 24)
	return s
}

func (s *testScreen) Init() (err error) {
	s.initOnce.Do(func() { err = s.SimulationScreen.Init() })
	return err
}

func (s *testScreen) Fini() {
	s.finiOnce.Do(func() {
		s.SimulationScreen.Fini()
		close(s.done)
	})
}

// runApp starts the current tui.App on screen and stops it when the test
// ends, so its event loop cannot touch the global tui.App of the next test
func runApp(t *testing.T, screen *testScreen) {
	t.Helper()
	app := tui.App
	go app.Run()
	t.Cleanup(func() {
		app.PostFunc(app.Application.Quit)
		select {
		case <-screen.done:
		case <-time.After(e2eTimeout):
			t.Error("app did not stop")
		}
	})
}

func startApp(t *testing.T, state tui.State, readOnly bool) tcell.SimulationScreen {
	t.Helper()

	screen := newTestScreen(t)

	if state.IdleTimeout == 0 {
		state.IdleTimeout = e2eIdleTimeout
	}

	// Reset the global App
	tui.App = &tui.Application{}
	tui.Setup(screen, state, readOnly)
	runApp(t, screen)

	waitFor(t, screen, "Help", e2eTimeout)
	return screen
}

func startAppWithRef(t *testing.T, db *kdbx.Database, readOnly bool) tcell.SimulationScreen {
	t.Helper()

	screen := newTestScreen(t)

	// Reset the global App
	tui.App = &tui.Application{}

	group := &db.GetRootGroup().Groups[0]
	entry := db.GetEntry(group.Entries[0].UUID)
	var ref string
	for _, path := range db.GetEntryPaths() {
		if strings.Contains(path, entry.GetTitle()) {
			ref = path
			break
		}
	}
	state := tui.State{
		Database:    db,
		Group:       group,
		Entry:       entry.Copy(),
		Reference:   ref,
		IdleTimeout: e2eIdleTimeout,
	}

	tui.Setup(screen, state, readOnly)
	runApp(t, screen)

	waitFor(t, screen, entry.GetTitle(), e2eTimeout)
	return screen
}

func readScreen(screen tcell.SimulationScreen) string {
	out := make(chan string, 1)
	tui.App.PostFunc(func() { out <- screenText(screen) })
	select {
	case s := <-out:
		return s
	case <-time.After(e2eTimeout):
		return "<event loop is not running>"
	}
}

func screenText(screen tcell.SimulationScreen) string {
	cells, width, height := screen.GetContents()
	var b strings.Builder
	for y := range height {
		for x := range width {
			idx := y*width + x
			if idx >= len(cells) {
				b.WriteRune(' ')
				continue
			}
			cell := cells[idx]
			if len(cell.Runes) > 0 && cell.Runes[0] != 0 {
				b.WriteRune(cell.Runes[0])
			} else {
				b.WriteRune(' ')
			}
		}
		b.WriteRune('\n')
	}
	return b.String()
}

func waitFor(t *testing.T, screen tcell.SimulationScreen, text string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(readScreen(screen), text) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q on screen.\nScreen content:\n%s", text, readScreen(screen))
}

func waitForAbsent(t *testing.T, screen tcell.SimulationScreen, text string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !strings.Contains(readScreen(screen), text) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("text %q still present on screen after timeout.\nScreen content:\n%s", text, readScreen(screen))
}

func typeText(screen tcell.SimulationScreen, text string) {
	for _, r := range text {
		screen.InjectKey(tcell.KeyRune, r, 0)
	}
}

func navigateToEntryList(t *testing.T, screen tcell.SimulationScreen) {
	t.Helper()
	screen.InjectKey(tcell.KeyCtrlP, 0, tcell.ModCtrl)
	waitFor(t, screen, "Search", e2eTimeout)
}

func selectEntry(t *testing.T, screen tcell.SimulationScreen, searchText string) {
	t.Helper()
	typeText(screen, searchText)
	screen.InjectKey(tcell.KeyEnter, 0, 0)
}

func TestCreateEntryAndSave(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	// Create new entry (^N)
	screen.InjectKey(tcell.KeyCtrlN, 0, tcell.ModCtrl)
	waitFor(t, screen, "New", e2eTimeout)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Navigate to Password field (Title -> UserName -> Password)
	screen.InjectKey(tcell.KeyDown, 0, 0)
	screen.InjectKey(tcell.KeyDown, 0, 0)
	// Reveal password (^R)
	screen.InjectKey(tcell.KeyCtrlR, 0, tcell.ModCtrl)
	waitForAbsent(t, screen, "********", e2eTimeout)

	// Save (^O) -> Confirm (Y)
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Create", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "created successfully", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)

	// Open entry list (^P) and verify
	screen.InjectKey(tcell.KeyCtrlP, 0, tcell.ModCtrl)
	waitFor(t, screen, tui.App.State.Reference, e2eTimeout)
}

func TestCreateEntryAndDismissSave(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	screen.InjectKey(tcell.KeyCtrlN, 0, tcell.ModCtrl)
	waitFor(t, screen, "New", e2eTimeout)

	// Save -> Dismiss (N)
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Create", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitFor(t, screen, "not created", e2eTimeout)

	// Open entry list (^P) and verify
	screen.InjectKey(tcell.KeyCtrlP, 0, tcell.ModCtrl)
	waitForAbsent(t, screen, tui.App.State.Reference, e2eTimeout)
}

func TestCreateEntryModifyThenCancel(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	screen.InjectKey(tcell.KeyCtrlN, 0, tcell.ModCtrl)
	waitFor(t, screen, "New", e2eTimeout)

	// Type in a field
	typeText(screen, "TestEntry")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Cancel (ESC) — [MODIFIED] stays because it's a new entry
	screen.InjectKey(tcell.KeyEsc, 0, 0)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)
	waitFor(t, screen, "Help", e2eTimeout)
}

func TestViewEntryAndRevealPassword(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)
	waitFor(t, screen, ghUser, e2eTimeout)

	// Password should be masked initially
	waitFor(t, screen, "********", e2eTimeout)

	// Navigate to Password field (Title → UserName → Password)
	screen.InjectKey(tcell.KeyDown, 0, 0)
	screen.InjectKey(tcell.KeyDown, 0, 0)

	// Reveal password (^R)
	screen.InjectKey(tcell.KeyCtrlR, 0, tcell.ModCtrl)
	waitFor(t, screen, ghPassword, e2eTimeout)
}

func TestViewEntryModifyThenCancel(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)
	waitFor(t, screen, ghUser, e2eTimeout)

	// Select User field -> Delete content -> Type New Content
	screen.InjectKey(tcell.KeyDown, 0, 0)
	for range len(ghUser) {
		screen.InjectKey(tcell.KeyDelete, 0, 0)
	}
	typeText(screen, "Modified")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)
	waitForAbsent(t, screen, ghUser, e2eTimeout)

	// Cancel (ESC) — entry returns to previous state
	screen.InjectKey(tcell.KeyEsc, 0, 0)
	waitFor(t, screen, "GitHub", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)
}

func TestViewEntryModifyThenLeave(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)
	waitFor(t, screen, ghUser, e2eTimeout)

	// Select User field -> Delete content -> Type New Content
	screen.InjectKey(tcell.KeyDown, 0, 0)
	for range len(ghUser) {
		screen.InjectKey(tcell.KeyDelete, 0, 0)
	}
	typeText(screen, "Modified")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)
	waitForAbsent(t, screen, ghUser, e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlP, 0, tcell.ModCtrl)
	waitFor(t, screen, "Navigate away", e2eTimeout)
}

func TestViewEntryModifyHiddenFieldThenCancel(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)

	screen.InjectKey(tcell.KeyDown, 0, 0)
	screen.InjectKey(tcell.KeyDown, 0, 0)
	typeText(screen, "Modified")
	// Notify that needs reveal
	waitFor(t, screen, "Reveal", e2eTimeout)
	// Reveal
	screen.InjectKey(tcell.KeyCtrlR, 0, tcell.ModCtrl)
	// Password did not change
	waitFor(t, screen, ghPassword, e2eTimeout)
	typeText(screen, "Modified")
	// Now password has changed
	waitFor(t, screen, "Modified", e2eTimeout)

	// Cancel (ESC) — entry returns to previous state
	screen.InjectKey(tcell.KeyEsc, 0, 0)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)
	waitFor(t, screen, "********", e2eTimeout)
	screen.InjectKey(tcell.KeyDown, 0, 0)
	screen.InjectKey(tcell.KeyDown, 0, 0)
	screen.InjectKey(tcell.KeyCtrlR, 0, tcell.ModCtrl)
	// Password was restored
	waitFor(t, screen, ghPassword, e2eTimeout)
}

func TestViewEntryUpdateTitle(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)

	// Update title
	typeText(screen, "asdf1234")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Save -> Confirm
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "saved successfully", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)

	navigateToEntryList(t, screen)
	waitFor(t, screen, "asdf1234", e2eTimeout)
}

func TestViewEntryModifyThenSave(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)

	// Navigate to UserName field
	screen.InjectKey(tcell.KeyDown, 0, 0)
	typeText(screen, "2")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Save -> Confirm
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "saved successfully", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)

	waitFor(t, screen, "saved successfully", e2eTimeout)
}

func TestTabNavigation(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)

	// Navigate to UserName field
	screen.InjectKey(tcell.KeyTab, 0, 0)
	typeText(screen, "2")
	waitFor(t, screen, "2"+ghUser, e2eTimeout)

	// Navigate back to title
	screen.InjectKey(tcell.KeyBacktab, 0, 0)
	typeText(screen, "3")
	waitFor(t, screen, "3GitHub", e2eTimeout)

	// Wrap around back to title
	screen.InjectKey(tcell.KeyTab, 0, 0)
	screen.InjectKey(tcell.KeyTab, 0, 0)
	screen.InjectKey(tcell.KeyTab, 0, 0)
	typeText(screen, "4")
	waitFor(t, screen, "34GitHub", e2eTimeout)

	// Wrap back to UserName
	screen.InjectKey(tcell.KeyBacktab, 0, 0)
	screen.InjectKey(tcell.KeyBacktab, 0, 0)
	typeText(screen, "5")
	waitFor(t, screen, "25"+ghUser, e2eTimeout)
}

func TestViewEntryUpdateGroupAndSave(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)

	// Change group (^K)
	screen.InjectKey(tcell.KeyCtrlK, 0, tcell.ModCtrl)
	waitFor(t, screen, "Select group", e2eTimeout)

	// Select the root "TestDB" group
	typeText(screen, "TestDB")
	waitFor(t, screen, "TestDB", e2eTimeout)
	screen.InjectKey(tcell.KeyEnter, 0, 0)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Save → Confirm
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "saved successfully", e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlP, 0, tcell.ModCtrl)
	waitFor(t, screen, "TestDB/GitHub", e2eTimeout)
}

func TestViewEntryUpdateGroupAndCancel(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)
	waitFor(t, screen, "Coding", e2eTimeout)

	// Change group (^K)
	screen.InjectKey(tcell.KeyCtrlK, 0, tcell.ModCtrl)
	waitFor(t, screen, "Select group", e2eTimeout)

	typeText(screen, "TestDB")
	time.Sleep(100 * time.Millisecond)
	screen.InjectKey(tcell.KeyEnter, 0, 0)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)
	waitFor(t, screen, "TestDB", e2eTimeout)
	waitForAbsent(t, screen, "Coding", e2eTimeout)

	// Cancel
	screen.InjectKey(tcell.KeyEsc, 0, 0)

	// Should return to entry view with original group
	waitFor(t, screen, "Coding", e2eTimeout)
}

func TestViewEntryDismissDeletion(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)

	// Delete -> Say No
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, "Delete", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitFor(t, screen, "not deleted", e2eTimeout)

	// Verify entry still in list
	navigateToEntryList(t, screen)
	waitFor(t, screen, "GitHub", e2eTimeout)
}

func TestListEntriesDismissDeletion(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	// First entry is auto-focused; delete from list view
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, "Delete", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitFor(t, screen, "not deleted", e2eTimeout)

	waitFor(t, screen, "GitHub", e2eTimeout)
}

func TestViewEntryAndDelete(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)

	// Delete → Confirm
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, "Delete", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "deleted successfully", e2eTimeout)

	// Should navigate to entry list
	waitFor(t, screen, "Search", e2eTimeout)
	waitForAbsent(t, screen, "Coding/GitHub", e2eTimeout)
}

func TestListEntriesAndDelete(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	typeText(screen, "GitHub")
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, "Delete", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "deleted successfully", e2eTimeout)
	waitForAbsent(t, screen, "Coding/GitHub", e2eTimeout)
}

func TestGroupCancelsUpdates(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)

	// Make the entry dirty
	typeText(screen, "x")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Try to change group — should show confirmation
	screen.InjectKey(tcell.KeyCtrlK, 0, tcell.ModCtrl)
	waitFor(t, screen, "Navigate away", e2eTimeout)
}

func TestReadOnly(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, true)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")

	waitFor(t, screen, "READ ONLY", e2eTimeout)

	// Try update the record
	typeText(screen, "new username")
	waitFor(t, screen, "Cannot update", e2eTimeout)

	// Try ^K (change group)
	screen.InjectKey(tcell.KeyCtrlK, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot select group", e2eTimeout)

	// Try ^O (save)
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot save", e2eTimeout)

	// Try ^D (delete)
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot delete", e2eTimeout)

	// Try ^Y (field settings)
	screen.InjectKey(tcell.KeyCtrlY, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot edit field settings", e2eTimeout)

	// Try ^T (create field)
	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot create field", e2eTimeout)

	// Try ^N (create)
	screen.InjectKey(tcell.KeyCtrlN, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot create. Archive", e2eTimeout)

	// Ensure navigation works as expected
	screen.InjectKey(tcell.KeyCtrlP, 0, tcell.ModCtrl)
	typeText(screen, "gitlab")
	screen.InjectKey(tcell.KeyEnter, 0, 0)
	waitFor(t, screen, glUser, e2eTimeout)
}

func TestReadOnlyWithRef(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)

	screen := startAppWithRef(t, db, true)
	waitFor(t, screen, "READ ONLY", e2eTimeout)

	// Try update the record
	typeText(screen, "new username")
	waitFor(t, screen, "Cannot update", e2eTimeout)

	// Try ^K (change group)
	screen.InjectKey(tcell.KeyCtrlK, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot select group", e2eTimeout)

	// Try ^O (save)
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot save", e2eTimeout)

	// Try ^D (delete)
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot delete", e2eTimeout)

	// Try ^Y (field settings)
	screen.InjectKey(tcell.KeyCtrlY, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot edit field settings", e2eTimeout)

	// Try ^T (create field)
	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot create field", e2eTimeout)

	// Try ^N (create)
	screen.InjectKey(tcell.KeyCtrlN, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot create. Archive", e2eTimeout)

	// Ensure navigation works as expected
	screen.InjectKey(tcell.KeyCtrlP, 0, tcell.ModCtrl)
	typeText(screen, "gitlab")
	screen.InjectKey(tcell.KeyEnter, 0, 0)
	waitFor(t, screen, glUser, e2eTimeout)
}

func TestViewAndRevealPasswordWithRef(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startAppWithRef(t, db, true)

	waitFor(t, screen, "********", e2eTimeout)

	// Navigate to Password field
	screen.InjectKey(tcell.KeyDown, 0, 0)
	screen.InjectKey(tcell.KeyDown, 0, 0)

	screen.InjectKey(tcell.KeyCtrlR, 0, tcell.ModCtrl)
	waitFor(t, screen, "ghpass123", e2eTimeout)
}

func TestViewModifyThenCancelWithRef(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startAppWithRef(t, db, false)

	screen.InjectKey(tcell.KeyDown, 0, 0)
	for range len(ghUser) {
		screen.InjectKey(tcell.KeyDelete, 0, 0)
	}
	typeText(screen, "Modified")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)
	waitForAbsent(t, screen, ghUser, e2eTimeout)

	// Cancel (ESC) — entry returns to previous state
	screen.InjectKey(tcell.KeyEsc, 0, 0)
	waitFor(t, screen, "GitHub", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)
}

func TestViewUpdateTitleWithRef(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startAppWithRef(t, db, false)

	// Update title
	typeText(screen, "asdf1234")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Save -> Confirm
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "saved successfully", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)

	navigateToEntryList(t, screen)
	waitFor(t, screen, "asdf1234", e2eTimeout)
}

func TestViewModifyThenSaveWithRef(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startAppWithRef(t, db, false)

	// Navigate to UserName field
	screen.InjectKey(tcell.KeyDown, 0, 0)
	typeText(screen, "2")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Save -> Confirm
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "saved successfully", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)

	waitFor(t, screen, "saved successfully", e2eTimeout)
}

func TestUpdateGroupAndSaveWithRef(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startAppWithRef(t, db, false)

	// Change group (^K)
	screen.InjectKey(tcell.KeyCtrlK, 0, tcell.ModCtrl)
	waitFor(t, screen, "Select group", e2eTimeout)

	// Select the root "TestDB" group
	typeText(screen, "TestDB")
	time.Sleep(100 * time.Millisecond)
	screen.InjectKey(tcell.KeyEnter, 0, 0)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Save → Confirm
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "saved successfully", e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlP, 0, tcell.ModCtrl)
	waitFor(t, screen, "TestDB/GitHub", e2eTimeout)
}

func TestViewUpdateGroupAndCancelWithRef(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startAppWithRef(t, db, false)

	// Change group (^K)
	screen.InjectKey(tcell.KeyCtrlK, 0, tcell.ModCtrl)
	waitFor(t, screen, "Select group", e2eTimeout)

	typeText(screen, "TestDB")
	time.Sleep(100 * time.Millisecond)
	screen.InjectKey(tcell.KeyEnter, 0, 0)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)
	waitFor(t, screen, "TestDB", e2eTimeout)
	waitForAbsent(t, screen, "Coding", e2eTimeout)

	// Cancel
	screen.InjectKey(tcell.KeyEsc, 0, 0)

	// Should return to entry view with original group
	waitFor(t, screen, "Coding", e2eTimeout)
}

func TestViewDismissDeletionWithRef(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startAppWithRef(t, db, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)

	// Delete -> Say No
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, "Delete", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitFor(t, screen, "not deleted", e2eTimeout)

	// Verify entry still in list
	navigateToEntryList(t, screen)
	waitFor(t, screen, "GitHub", e2eTimeout)
}

func TestEntryListShowsAllEntries(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)

	// Both entries visible
	waitFor(t, screen, "Coding/GitHub", e2eTimeout)
	waitFor(t, screen, "Coding/GitLab", e2eTimeout)
	// Counter shows total
	waitFor(t, screen, "2/2", e2eTimeout)
}

func TestEntryListFuzzySearch(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)

	// Type a query that matches only GitHub
	typeText(screen, "Hub")
	waitFor(t, screen, "Coding/GitHub", e2eTimeout)
	waitForAbsent(t, screen, "Coding/GitLab", e2eTimeout)
	waitFor(t, screen, "1/2", e2eTimeout)
}

func TestEntryListEmptyState(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)

	// Type a query that matches nothing
	typeText(screen, "zzzzz")
	waitFor(t, screen, "No Results", e2eTimeout)
	waitFor(t, screen, "0/2", e2eTimeout)
}

func TestEntryListArrowNavigation(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)

	// First entry is focused by default (has "> " prefix)
	waitFor(t, screen, "> ", e2eTimeout)

	// Move down — focus should shift to second entry
	screen.InjectKey(tcell.KeyDown, 0, 0)
	time.Sleep(50 * time.Millisecond)

	s := readScreen(screen)
	lines := strings.Split(s, "\n")
	firstFocused, secondFocused := false, false
	for _, line := range lines {
		if strings.Contains(line, "> ") && strings.Contains(line, "GitHub") {
			firstFocused = true
		}
		if strings.Contains(line, "> ") && strings.Contains(line, "GitLab") {
			secondFocused = true
		}
	}

	if firstFocused {
		t.Error("first entry should not be focused after pressing Down")
	}
	if !secondFocused {
		t.Error("second entry should be focused after pressing Down")
	}

	// Move up — focus should return to first entry
	screen.InjectKey(tcell.KeyUp, 0, 0)
	time.Sleep(50 * time.Millisecond)

	s = readScreen(screen)
	lines = strings.Split(s, "\n")
	firstFocused, secondFocused = false, false
	for _, line := range lines {
		if strings.Contains(line, "> ") && strings.Contains(line, "GitHub") {
			firstFocused = true
		}
		if strings.Contains(line, "> ") && strings.Contains(line, "GitLab") {
			secondFocused = true
		}
	}

	if !firstFocused {
		t.Error("first entry should be focused after pressing Up")
	}
	if secondFocused {
		t.Error("second entry should not be focused after pressing Up")
	}
}

func TestViewAndDeleteWithRef(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startAppWithRef(t, db, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, "GitHub", e2eTimeout)

	// Delete → Confirm
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, "Delete", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "deleted successfully", e2eTimeout)

	// Should navigate to entry list
	waitFor(t, screen, "Search", e2eTimeout)
	waitForAbsent(t, screen, "Coding/GitHub", e2eTimeout)
}

// makeCustomFieldsEntry returns an entry whose custom fields come before the
// standard ones, and whose URL and Notes are empty
func makeCustomFieldsEntry() gokeepasslib.Entry {
	entry := gokeepasslib.NewEntry()
	entry.Values = append(entry.Values,
		gokeepasslib.ValueData{Key: "ApiKey", Value: gokeepasslib.V{Content: "apikey123"}},
		gokeepasslib.ValueData{Key: "Title", Value: gokeepasslib.V{Content: "Custom"}},
		gokeepasslib.ValueData{Key: "Region", Value: gokeepasslib.V{Content: "eu-west-1"}},
		gokeepasslib.ValueData{Key: "UserName", Value: gokeepasslib.V{Content: "customuser"}},
		gokeepasslib.ValueData{Key: "Password", Value: gokeepasslib.V{Content: "custompass", Protected: wrappers.NewBoolWrapper(true)}},
		gokeepasslib.ValueData{Key: "URL", Value: gokeepasslib.V{Content: ""}},
		gokeepasslib.ValueData{Key: "Notes", Value: gokeepasslib.V{Content: ""}},
	)
	return entry
}

// lineOf returns the index of the first screen line containing text, or -1
func lineOf(screen tcell.SimulationScreen, text string) int {
	for i, line := range strings.Split(readScreen(screen), "\n") {
		if strings.Contains(line, text) {
			return i
		}
	}
	return -1
}

func TestStandardFieldsShowFirst(t *testing.T) {
	filePath, password := makeTestKdbxFileWithEntries(t, makeCustomFieldsEntry())
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "Custom")
	waitFor(t, screen, "ApiKey:", e2eTimeout)

	standard := []string{"Title:", "UserName:", "Password:", "URL:", "Notes:"}
	custom := []string{"ApiKey:", "Region:"}

	lastStandard := -1
	for _, label := range standard {
		line := lineOf(screen, label)
		if line < 0 {
			t.Fatalf("standard field %q not on screen.\nScreen content:\n%s", label, readScreen(screen))
		}
		lastStandard = max(lastStandard, line)
	}

	for _, label := range custom {
		line := lineOf(screen, label)
		if line <= lastStandard {
			t.Errorf("custom field %q (line %d) should come after all standard fields (last at line %d).\nScreen content:\n%s", label, line, lastStandard, readScreen(screen))
		}
	}
}

func TestStandardFieldsShowWhenEmpty(t *testing.T) {
	filePath, password := makeTestKdbxFileWithEntries(t, makeCustomFieldsEntry())
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "Custom")
	waitFor(t, screen, "customuser", e2eTimeout)

	waitFor(t, screen, "URL:", e2eTimeout)
	waitFor(t, screen, "Notes:", e2eTimeout)
}

func TestStandardFieldsCannotBeEdited(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	// Title, UserName, Password
	for range 3 {
		screen.InjectKey(tcell.KeyCtrlY, 0, tcell.ModCtrl)
		waitFor(t, screen, "Standard fields cannot be changed", e2eTimeout)
		screen.InjectKey(tcell.KeyDown, 0, 0)
	}
}

func TestCustomFieldCannotUseStandardLabel(t *testing.T) {
	filePath, password := makeTestKdbxFileWithEntries(t, makeCustomFieldsEntry())
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "Custom")
	waitFor(t, screen, "ApiKey:", e2eTimeout)

	// Skip the standard fields (Title, UserName, Password, URL, Notes) to reach ApiKey
	for range 5 {
		screen.InjectKey(tcell.KeyDown, 0, 0)
	}

	// Open field settings (^Y)
	screen.InjectKey(tcell.KeyCtrlY, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label:", e2eTimeout)

	// Replace the label with a standard one
	for range len("ApiKey") {
		screen.InjectKey(tcell.KeyDelete, 0, 0)
	}
	typeText(screen, kdbx.PASSWORD_KEY)
	waitFor(t, screen, "Label: Password ", e2eTimeout)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Try ^O (save): it is refused without asking for confirmation
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, `Label "Password" is reserved for standard fields`, e2eTimeout)
	waitForAbsent(t, screen, "Save changes?", e2eTimeout)

	// The field was not renamed
	if db.GetEntry(db.GetRootGroup().Groups[0].Entries[2].UUID).GetContent("ApiKey") != "apikey123" {
		t.Error("custom field should not have been renamed")
	}
}

// fileEntry returns the GitHub entry as saved on disk
func fileEntry(t *testing.T, filePath, password string) *kdbx.Entry {
	t.Helper()
	saved := openTestDatabase(t, filePath, password)
	return saved.GetEntry(saved.GetRootGroup().Groups[0].Entries[0].UUID)
}

func TestCreateFieldAndSave(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	// Create field (^T) with a blank, unprotected default
	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)
	waitFor(t, screen, "Protected: [ ]", e2eTimeout)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Rename it
	for range len(kdbx.DEFAULT_CUSTOM_FIELD_KEY) {
		screen.InjectKey(tcell.KeyDelete, 0, 0)
	}
	typeText(screen, "Pin")
	waitFor(t, screen, "Label: Pin ", e2eTimeout)

	// Save (^O) → Confirm
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes?", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, `Field "Pin" saved successfully`, e2eTimeout)

	// Back in the entry view, with the new field
	waitFor(t, screen, ghUser, e2eTimeout)
	waitFor(t, screen, "Pin:", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)

	if fileEntry(t, filePath, password).Get("Pin") == nil {
		t.Error("created field should be saved to file")
	}
}
func TestCreateFieldAndDismissSave(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)

	// Save (^O) → Dismiss
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes?", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitFor(t, screen, "Field was not saved", e2eTimeout)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)

	if fileEntry(t, filePath, password).Get(kdbx.DEFAULT_CUSTOM_FIELD_KEY) != nil {
		t.Error("dismissed field should not be saved")
	}
}
func TestCreateFieldAndCancel(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	// Cancel (ESC) → back to the entry, field is lost
	screen.InjectKey(tcell.KeyEsc, 0, 0)
	waitFor(t, screen, "Updates were not saved", e2eTimeout)
	waitFor(t, screen, ghUser, e2eTimeout)
	waitForAbsent(t, screen, kdbx.DEFAULT_CUSTOM_FIELD_KEY+":", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)
}
func TestFieldSettingsOnDirtyEntry(t *testing.T) {
	filePath, password := makeTestKdbxFileWithEntries(t, makeCustomFieldsEntry())
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "Custom")
	waitFor(t, screen, "ApiKey:", e2eTimeout)

	// Edit the title
	typeText(screen, "1")
	waitFor(t, screen, "1Custom", e2eTimeout)

	// Try ^T (create field)
	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot create field. Save the entry first.", e2eTimeout)

	// Try ^Y (field settings) on ApiKey
	for range 5 {
		screen.InjectKey(tcell.KeyDown, 0, 0)
	}
	screen.InjectKey(tcell.KeyCtrlY, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot edit field settings. Save the entry first.", e2eTimeout)
	waitForAbsent(t, screen, "Label:", e2eTimeout)
}
func TestUpdateCustomFieldAndSave(t *testing.T) {
	filePath, password := makeTestKdbxFileWithEntries(t, makeCustomFieldsEntry())
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "Custom")
	waitFor(t, screen, "ApiKey:", e2eTimeout)

	// Skip the standard fields (Title, UserName, Password, URL, Notes) to reach ApiKey
	for range 5 {
		screen.InjectKey(tcell.KeyDown, 0, 0)
	}
	screen.InjectKey(tcell.KeyCtrlY, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: ApiKey", e2eTimeout)

	for range len("ApiKey") {
		screen.InjectKey(tcell.KeyDelete, 0, 0)
	}
	typeText(screen, "Token")
	waitFor(t, screen, "Label: Token ", e2eTimeout)

	// Save (^O) → Confirm
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes?", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, `Field "Token" saved successfully`, e2eTimeout)
	waitFor(t, screen, "Token:", e2eTimeout)

	saved := openTestDatabase(t, filePath, password)
	entry := saved.GetEntry(saved.GetRootGroup().Groups[0].Entries[2].UUID)
	if entry.Get("ApiKey") != nil || entry.GetContent("Token") != "apikey123" {
		t.Error("custom field should be renamed in the saved file")
	}
}
func TestCreateFieldWithDuplicateLabel(t *testing.T) {
	filePath, password := makeTestKdbxFileWithEntries(t, makeCustomFieldsEntry())
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "Custom")
	waitFor(t, screen, "ApiKey:", e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)

	// Use the label of an existing custom field
	for range len(kdbx.DEFAULT_CUSTOM_FIELD_KEY) {
		screen.InjectKey(tcell.KeyDelete, 0, 0)
	}
	typeText(screen, "ApiKey")
	waitFor(t, screen, "Label: ApiKey ", e2eTimeout)

	// Try ^O (save): it is refused without asking for confirmation
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, `Label "ApiKey" is already in use`, e2eTimeout)
	waitForAbsent(t, screen, "Save changes?", e2eTimeout)
}

func TestCreateFieldOnUnsavedEntry(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	// Create new entry (^N), then try ^T before saving it
	screen.InjectKey(tcell.KeyCtrlN, 0, tcell.ModCtrl)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)
	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot create field. Save the entry first.", e2eTimeout)
	waitForAbsent(t, screen, "Label:", e2eTimeout)
}
func TestCreateFieldThenLeave(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)

	// Navigating away (^P) is guarded → Dismiss keeps the new field
	screen.InjectKey(tcell.KeyCtrlP, 0, tcell.ModCtrl)
	waitFor(t, screen, "Navigate away?", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)

	// Navigating away (^P) → Confirm loses it
	screen.InjectKey(tcell.KeyCtrlP, 0, tcell.ModCtrl)
	waitFor(t, screen, "Navigate away?", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "Search", e2eTimeout)

	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)
	waitForAbsent(t, screen, kdbx.DEFAULT_CUSTOM_FIELD_KEY+":", e2eTimeout)
}

func TestCreateFieldThenHelp(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)
	for range len(kdbx.DEFAULT_CUSTOM_FIELD_KEY) {
		screen.InjectKey(tcell.KeyDelete, 0, 0)
	}
	typeText(screen, "Pin")
	waitFor(t, screen, "Label: Pin ", e2eTimeout)

	// Help (^G) is not guarded → ESC goes back to the field with its edits
	screen.InjectKey(tcell.KeyCtrlG, 0, tcell.ModCtrl)
	waitFor(t, screen, "Help Text", e2eTimeout)
	waitForAbsent(t, screen, "Navigate away?", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)

	// Help (^G) on help is a no-op → a single ESC goes back to the field
	screen.InjectKey(tcell.KeyCtrlG, 0, tcell.ModCtrl)
	waitFor(t, screen, "Help Text", e2eTimeout)

	screen.InjectKey(tcell.KeyEsc, 0, 0)
	waitFor(t, screen, "Label: Pin ", e2eTimeout)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)
}

func TestCreateFieldThenGroups(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)

	// Groups (^K) is guarded → Dismiss keeps the new field
	screen.InjectKey(tcell.KeyCtrlK, 0, tcell.ModCtrl)
	waitFor(t, screen, "Navigate away?", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)

	// Groups (^K) → Confirm loses it
	screen.InjectKey(tcell.KeyCtrlK, 0, tcell.ModCtrl)
	waitFor(t, screen, "Navigate away?", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, "Select group for", e2eTimeout)
}

func TestDeleteCustomField(t *testing.T) {
	filePath, password := makeTestKdbxFileWithEntries(t, makeCustomFieldsEntry())
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "Custom")
	waitFor(t, screen, "ApiKey:", e2eTimeout)

	for range 5 {
		screen.InjectKey(tcell.KeyDown, 0, 0)
	}
	screen.InjectKey(tcell.KeyCtrlY, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: ApiKey", e2eTimeout)

	// Edit the label, then delete (^D) → Confirm
	typeText(screen, "1")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, `Delete "ApiKey"?`, e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	waitFor(t, screen, `Field "ApiKey" deleted successfully`, e2eTimeout)

	// Back in the entry view, without the field
	waitFor(t, screen, "Region:", e2eTimeout)
	waitForAbsent(t, screen, "ApiKey:", e2eTimeout)
	waitForAbsent(t, screen, "[MODIFIED]", e2eTimeout)

	saved := openTestDatabase(t, filePath, password)
	entry := saved.GetEntry(saved.GetRootGroup().Groups[0].Entries[2].UUID)
	if entry.Get("ApiKey") != nil || entry.Get("1ApiKey") != nil {
		t.Error("deleted field should be removed from the saved file")
	}
	if entry.GetContent("Region") != "eu-west-1" {
		t.Error("other custom fields should be kept")
	}
}

func TestDismissDeleteCustomField(t *testing.T) {
	filePath, password := makeTestKdbxFileWithEntries(t, makeCustomFieldsEntry())
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "Custom")
	waitFor(t, screen, "ApiKey:", e2eTimeout)

	for range 5 {
		screen.InjectKey(tcell.KeyDown, 0, 0)
	}
	screen.InjectKey(tcell.KeyCtrlY, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: ApiKey", e2eTimeout)

	// Delete (^D) → Dismiss
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, `Delete "ApiKey"?`, e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitFor(t, screen, "Field was not deleted", e2eTimeout)
	waitFor(t, screen, "Label: ApiKey", e2eTimeout)

	saved := openTestDatabase(t, filePath, password)
	if saved.GetEntry(saved.GetRootGroup().Groups[0].Entries[2].UUID).Get("ApiKey") == nil {
		t.Error("dismissed deletion should keep the field")
	}
}

func TestDeleteUnsavedField(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY, e2eTimeout)

	// Try ^D (delete): it is refused without asking for confirmation
	screen.InjectKey(tcell.KeyCtrlD, 0, tcell.ModCtrl)
	waitFor(t, screen, "Cannot delete field. Field was not saved.", e2eTimeout)
	waitForAbsent(t, screen, "Delete \"", e2eTimeout)
	waitFor(t, screen, "Label: "+kdbx.DEFAULT_CUSTOM_FIELD_KEY+" ", e2eTimeout)
}

func TestFieldDismissSaveKeepsFocus(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlT, 0, tcell.ModCtrl)
	waitFor(t, screen, "Protected: [ ]", e2eTimeout)

	// Focus the checkbox, then Save (^O) → Dismiss
	screen.InjectKey(tcell.KeyTab, 0, 0)
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes?", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitFor(t, screen, "Field was not saved", e2eTimeout)

	// The checkbox is still focused
	screen.InjectKey(tcell.KeyEnter, 0, 0)
	waitFor(t, screen, "Protected: [X]", e2eTimeout)
}

func TestViewEntryDismissSaveKeepsEditsAndFocus(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)
	screen := startApp(t, tui.State{Database: db}, false)

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	// Edit UserName, then Save (^O) → Dismiss
	screen.InjectKey(tcell.KeyDown, 0, 0)
	typeText(screen, "2")
	waitFor(t, screen, "2"+ghUser, e2eTimeout)
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModCtrl)
	waitFor(t, screen, "Save changes?", e2eTimeout)
	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitFor(t, screen, "Entry was not saved", e2eTimeout)

	// The edit is kept and UserName is still focused
	typeText(screen, "3")
	waitFor(t, screen, "23"+ghUser, e2eTimeout)
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)
}

func TestViewEntryModifyThenHelpThenQuit(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)

	screen := newTestScreen(t)
	tui.App = &tui.Application{}
	tui.Setup(screen, tui.State{Database: db, IdleTimeout: e2eIdleTimeout}, false)
	runApp(t, screen)
	waitFor(t, screen, "Help", e2eTimeout)

	// Tall enough for the whole help text to fit
	screen.SetSize(80, 200)
	screen.PostEvent(tcell.NewEventResize(80, 200))

	navigateToEntryList(t, screen)
	selectEntry(t, screen, "GitHub")
	waitFor(t, screen, ghUser, e2eTimeout)

	screen.InjectKey(tcell.KeyDown, 0, 0)
	typeText(screen, "Modified")
	waitFor(t, screen, "[MODIFIED]", e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlG, 0, tcell.ModCtrl)
	waitFor(t, screen, "End of help", e2eTimeout)
	waitFor(t, screen, "Help Text", e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlX, 0, tcell.ModCtrl)
	waitFor(t, screen, "Are you sure", e2eTimeout)

	screen.InjectKey(tcell.KeyRune, 'N', 0)
	waitForAbsent(t, screen, "Are you sure", e2eTimeout)
	waitFor(t, screen, "Help Text", e2eTimeout)

	screen.InjectKey(tcell.KeyCtrlX, 0, tcell.ModCtrl)
	waitFor(t, screen, "Are you sure", e2eTimeout)

	screen.InjectKey(tcell.KeyRune, 'Y', 0)
	select {
	case <-screen.done:
	case <-time.After(e2eTimeout):
		t.Fatal("app did not quit after confirming")
	}
}

func TestIdleTimeoutQuitsAndPrintsMessage(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	stdout := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = stdout })

	screen := newTestScreen(t)
	tui.App = &tui.Application{}
	state := tui.State{Database: db, IdleTimeout: 300 * time.Millisecond}

	errs := make(chan error, 1)
	go func() { errs <- tui.RunWithScreen(screen, state, false) }()

	select {
	case err := <-errs:
		if err != nil {
			t.Fatalf("app returned an error: %v", err)
		}
	case <-time.After(e2eTimeout):
		t.Fatal("app did not quit after idle timeout")
	}

	w.Close()
	os.Stdout = stdout
	out, _ := io.ReadAll(r)
	if !strings.Contains(string(out), "Closed due to timeout (300ms)") {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestKeyPressResetsIdleTimeout(t *testing.T) {
	filePath, password := makeTestKdbxFile(t)
	db := openTestDatabase(t, filePath, password)

	screen := newTestScreen(t)
	tui.App = &tui.Application{}
	tui.Setup(screen, tui.State{Database: db, IdleTimeout: 500 * time.Millisecond}, false)
	runApp(t, screen)
	waitFor(t, screen, "Help", e2eTimeout)

	// Keep pressing keys for twice the timeout
	for range 10 {
		time.Sleep(100 * time.Millisecond)
		screen.InjectKey(tcell.KeyF12, 0, 0)
	}

	select {
	case <-screen.done:
		t.Fatal("app quit despite key presses")
	default:
	}

	select {
	case <-screen.done:
	case <-time.After(e2eTimeout):
		t.Fatal("app did not quit after idle timeout")
	}
}
