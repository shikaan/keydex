package tui

import (
	"fmt"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/gdamore/tcell/v2/views"
	"github.com/shikaan/keydex/pkg/errors"
	"github.com/shikaan/keydex/pkg/kdbx"
	"github.com/shikaan/keydex/pkg/log"
	"github.com/shikaan/keydex/tui/components"
	"github.com/shikaan/keydex/tui/components/status"
)

type Application struct {
	layout *Layout
	screen tcell.Screen

	LastFocused components.Focusable
	State       State

	lastWidget     views.Widget
	previousWidget views.Widget
	previousTitle  string
	isDirty        bool
	isReadOnly     bool
	hasTimedOut    bool

	notifyTimer *time.Timer
	notifiedAt  time.Time

	views.Application
}

func (a *Application) NavigateToWithoutDirtyGuard(newView func(tcell.Screen) views.Widget) {
	a.previousWidget = a.lastWidget
	a.previousTitle = a.layout.Title.GetTitle()
	a.lastWidget = newView(a.screen)
	a.layout.SetContent(a.lastWidget)
}

func (a *Application) NavigateBack() bool {
	if a.previousWidget == nil {
		return false
	}

	a.lastWidget, a.previousWidget = a.previousWidget, nil
	a.layout.SetContent(a.lastWidget)
	a.SetTitle(a.previousTitle)
	return true
}

func (a *Application) IsShowingHelp() bool {
	_, ok := a.lastWidget.(*HelpView)
	return ok
}

func (a *Application) NavigateTo(newView func(tcell.Screen) views.Widget) {
	if !a.isDirty {
		a.NavigateToWithoutDirtyGuard(newView)
		return
	}

	a.Confirm(
		"Navigate away? Unsaved changes will be lost.",
		func() {
			a.SetDirty(false)
			a.NavigateToWithoutDirtyGuard(newView)
		}, nil)
}

func (a *Application) Notify(msg string) {
	a.layout.Status.Notify(msg)
	a.notifiedAt = time.Now()

	if a.notifyTimer != nil {
		a.notifyTimer.Reset(status.NOTIFICATION_DURATION)
		return
	}

	a.notifyTimer = time.AfterFunc(status.NOTIFICATION_DURATION, func() {
		a.PostFunc(func() {
			// A newer notification may have arrived while this was queued
			if time.Since(a.notifiedAt) >= status.NOTIFICATION_DURATION {
				a.layout.Status.ClearNotification()
			}
		})
	})
}

func (a *Application) Confirm(msg string, onAccept func(), onReject func()) {
	if a.LastFocused != nil {
		a.LastFocused.SetFocus(false)
	}

	a.layout.Status.Confirm(
		msg,
		func() {
			if onAccept != nil {
				onAccept()
			}

			if a.LastFocused != nil {
				a.LastFocused.SetFocus(true)
			}
		},
		func() {
			if onReject != nil {
				onReject()
			}

			if a.LastFocused != nil {
				a.LastFocused.SetFocus(true)
			}
		},
	)
}

func (a *Application) SetTitle(title string) {
	a.layout.Title.SetTitle(title)
	a.layout.Title.SetDirty(a.isDirty)
}

func (a *Application) SetDirty(value bool) {
	a.isDirty = value
	a.layout.Title.SetDirty(value)
}

func (a *Application) IsDirty() bool {
	return a.isDirty
}

func (a *Application) LockCurrentDatabase(e error) {
	a.isReadOnly = true
	msg := "Could not save. Switching to read-only to preserve database integrity."
	a.Notify(msg)
	log.Error(msg, e)
}

func (a *Application) IsReadOnly() bool {
	return a.isReadOnly
}

func (a *Application) Quit() {
	if !a.IsDirty() {
		a.Application.Quit()
		return
	}

	a.Confirm(
		"Are you sure you want to quit and lose unsaved changes?",
		func() { a.Application.Quit() },
		nil,
	)
}

func (a *Application) CreateEmptyEntry() error {
	entry := a.State.Database.NewEntry()
	a.State.Entry = entry

	if a.State.Group == nil {
		a.State.Group = a.State.Database.GetRootGroup()
	}

	path, err := a.State.Database.MakeEntryEntityPath(entry, a.State.Group)
	if err != nil {
		return err
	}

	a.State.Reference = path
	a.SetDirty(true)
	return nil
}

func (a *Application) SaveEntry() {
	entry := a.State.Entry.Copy()
	if existingEntry := a.State.Database.GetEntry(entry.UUID); existingEntry != nil {
		*existingEntry.Entry = *entry.Entry
		entry = existingEntry
	}

	a.State.Entry = a.State.Database.MoveEntryToGroup(entry, a.State.Group).Copy()
}

func (a *Application) TimeOut() {
	App.PostFunc(func() {
		App.Application.Quit()
		a.hasTimedOut = true
	})
}

var App = &Application{}

type State struct {
	EntryField  *kdbx.EntryField
	Entry       *kdbx.Entry
	Group       *kdbx.Group
	Database    *kdbx.Database
	Reference   string
	IdleTimeout time.Duration
}

func (a *Application) SetScreen(screen tcell.Screen) {
	a.Application.SetScreen(screen)
	a.screen = screen
}

// This is exported only for test purposes
func Setup(screen tcell.Screen, state State, readOnly bool) {
	App.SetScreen(screen)
	App.State = state
	App.layout = NewLayout(screen)
	App.SetRootWidget(App.layout)
	App.isReadOnly = readOnly

	if state.Reference == "" {
		App.NavigateTo(NewHelpView)
	} else {
		App.NavigateTo(NewEntryView)
	}
}

func Run(state State, readOnly bool) error {
	screen, err := tcell.NewScreen()
	if err != nil {
		return errors.MakeError("Unable to start screen.", "tui")
	}
	return RunWithScreen(screen, state, readOnly)
}

// Like Run, but on the given screen. Exported for test purposes
func RunWithScreen(screen tcell.Screen, state State, readOnly bool) error {
	Setup(screen, state, readOnly)

	if err := App.Run(); err != nil {
		return err
	}

	// Needed because printing in the idleTimeout callback gets swallowed by
	// tcell's event loop
	if App.hasTimedOut {
		fmt.Println("Closed due to timeout (" + state.IdleTimeout.String() + ")")
	}
	return nil
}
