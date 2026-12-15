package tui

import (
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/gdamore/tcell/v2/views"
	"github.com/shikaan/keydex/tui/components"
	"github.com/shikaan/keydex/tui/components/status"
)

type Layout struct {
	Status *status.Status
	Title  *components.Title

	Screen tcell.Screen

	idleTimer *time.Timer
	once      sync.Once

	views.Panel
}

func (l *Layout) Draw() {
	l.once.Do(func() {
		l.idleTimer = time.AfterFunc(App.State.IdleTimeout, App.TimeOut)
	})

	l.Panel.Draw()
}

func (l *Layout) SetContent(w views.Widget) {
	l.Panel.SetContent(w)
	// Make sure the bottom panel is _always_ shown writing it last
	l.Panel.SetStatus(l.Status)
	l.Panel.SetTitle(l.Title)
	l.Resize()
}

func (l *Layout) HandleEvent(ev tcell.Event) bool {
	if _, ok := ev.(*tcell.EventKey); ok {
		if l.idleTimer != nil {
			l.idleTimer.Reset(App.State.IdleTimeout)
		}
	}

	// If there is a pending confirmation, keys go to the prompt only
	if l.Status.IsConfirming() {
		if _, ok := ev.(*tcell.EventKey); ok {
			return l.Status.HandleEvent(ev)
		}
		return l.Panel.HandleEvent(ev)
	}

	switch ev := ev.(type) {
	case *tcell.EventKey:
		if ev.Name() == "Ctrl+X" {
			App.Quit()
			return true
		}
		if ev.Name() == "Ctrl+P" {
			App.NavigateTo(NewEntryListView)
			return true
		}
		if ev.Name() == "Ctrl+G" {
			if !App.IsShowingHelp() {
				App.NavigateToWithoutDirtyGuard(NewHelpView)
			}
			return true
		}
		if ev.Name() == "Ctrl+N" {
			if App.IsReadOnly() {
				App.Notify("Cannot create. Archive in read-only mode.")
				return true
			}
			createEntry := func() {
				err := App.CreateEmptyEntry()

				if err != nil {
					App.Notify("Could not create. Check logs for details.")
					return
				}

				App.NavigateToWithoutDirtyGuard(NewEntryView)
			}

			if !App.IsDirty() {
				createEntry()
				return true
			}

			App.Confirm(
				"Navigate away? Unsaved changes will be lost.",
				func() {
					App.SetDirty(false)
					createEntry()
				}, nil)
			return true
		}
		if ev.Name() == "Ctrl+C" {
			handled := l.Panel.HandleEvent(ev)

			if !handled {
				App.Notify("No field selected for copy. Use ^X to close.")
			}

			return true
		}
		if ev.Key() == tcell.KeyEsc {
			if App.IsShowingHelp() && App.NavigateBack() {
				return true
			}

			if App.State.Entry == nil {
				App.Notify("No entry selected yet.")
				return true
			}

			if App.IsDirty() {
				App.Notify("Operation cancelled. Updates were not saved.")
				App.SetDirty(false)
			}

			// Group for entry is nil when the entry to be edited has just been created.
			// In that case, we will use the root group.
			group := App.State.Database.GetGroupForEntry(App.State.Entry)
			isNewEntry := group == nil

			if isNewEntry {
				group = App.State.Database.GetRootGroup()

				// If the entry is new, saving the database will incur a write on disk
				// This means the state is dirty, and we make sure it's reflected here.
				App.SetDirty(true)
			}
			App.State.Group = group

			if !isNewEntry {
				App.State.Entry = App.State.Database.GetEntry(App.State.Entry.UUID).Copy()
			}

			// Needed to reset group selection on cancelled operations
			App.NavigateToWithoutDirtyGuard(NewEntryView)
			return true
		}

		if ev.Key() == tcell.KeyRune {
			if l.Panel.HandleEvent(ev) {
				return true
			}

			if App.IsReadOnly() {
				App.Notify("Cannot update. Archive in read-only mode.")
				return true
			}

			return false
		}
	}
	return l.Panel.HandleEvent(ev)
}

// Returns a Layout component responsible for the shell of the application
// and of the routing in between pages
func NewLayout(screen tcell.Screen) *Layout {
	l := &Layout{}
	title := components.NewTitle(App.State.Database.Content.Meta.DatabaseName)
	s := status.NewStatus()

	t := views.NewText()
	t.SetText(" ")
	l.SetMenu(t)

	l.SetStatus(s)
	l.Status = s

	l.SetTitle(title)
	l.Title = title

	l.Screen = screen

	return l
}
