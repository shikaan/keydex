package cmd

import (
	"os"
	"time"

	"github.com/shikaan/keydex/pkg/credentials"
	"github.com/shikaan/keydex/pkg/errors"
	"github.com/shikaan/keydex/pkg/info"
	"github.com/shikaan/keydex/pkg/kdbx"
	"github.com/shikaan/keydex/pkg/log"
	"github.com/shikaan/keydex/tui"
	"github.com/spf13/cobra"
)

const DEFAULT_TIMEOUT = 5 * time.Minute

func orDefault(s string) string {
	if s == "" {
		return "n/a"
	}
	return s
}

var Open = &cobra.Command{
	Use:     "open [file] [reference]",
	Short:   "Open the entry editor for a reference.",
	Aliases: []string{"edit"},
	Long: `Open the entry editor for a reference.

Reads a 'reference' from the database at 'file' and opens the editor there. If no reference is passed, it opens the editor.

The 'file' is the the path to the *.kdbx database. It can be passed either as an argument or via the ` + ENV_DATABASE + ` environment variable.
The 'reference' can be passed as last argument; if the reference is missing, it opens the editor.
Use the 'list' command to get a list of all the references in the database.

See "Examples" for more details.`,
	Example: `  # Opens the "github" entry in the "coding" group in the "test" database at test.kdbx
  ` + info.NAME + ` open test.kdbx /test/coding/github

  # Open the editor for the test.kdbx database
  ` + info.NAME + ` open test.kdbx

  # Or with environment variables
  export ` + ENV_PASSPHRASE + `=${MY_SECRET_PHRASE}
  export ` + ENV_DATABASE + `=test.kdbx
  ` + info.NAME + ` open`,
	Args: cobra.MatchAll(
		cobra.MaximumNArgs(2),
		DatabaseMustBeDefined(),
	),
	RunE: func(cmd *cobra.Command, args []string) error {
		database, reference, key := ReadDatabaseArguments(cmd, args)
		readOnly, err := cmd.Flags().GetBool("read-only")
		if err != nil {
			return err
		}

		timeout, err := cmd.Flags().GetDuration("timeout")
		if err != nil {
			return err
		}

		if timeout < 0 {
			return errors.MakeError("Timeout cannot be negative.", "open")
		}

		if timeout == 0 {
			timeout = time.Duration(1<<63 - 1) // Infinity (~292 years)
		}

		log.Infof(
			"Using: database: %s, reference: %s, key: %s, read only: %t",
			database,
			orDefault(reference),
			orDefault(key),
			readOnly)

		if err = CheckDatabaseExists(database, "open"); err != nil {
			return err
		}

		passphrase := credentials.GetPassphrase(database, os.Getenv(ENV_PASSPHRASE))

		return open(database, key, passphrase, reference, readOnly, timeout)
	},
	DisableAutoGenTag: true,
}

func open(databasePath, keyPath, passphrase, reference string, readOnly bool, timeout time.Duration) error {
	database, err := kdbx.OpenFromPath(databasePath, passphrase, keyPath)
	if err != nil {
		return err
	}

	if reference == "" {
		return tui.Run(tui.State{
			Entry:       nil,
			Group:       nil,
			Database:    database,
			Reference:   reference,
			IdleTimeout: timeout,
		}, readOnly)
	}

	if entry := database.GetFirstEntryByPath(reference); entry != nil {
		if group := database.GetGroupForEntry(entry); group != nil {
			return tui.Run(tui.State{
				Entry:       entry.Copy(),
				Group:       group,
				Database:    database,
				Reference:   reference,
				IdleTimeout: timeout,
			}, readOnly)
		}
	}

	return errors.MakeError("Missing entry at "+reference+".", "open")
}
