package cmd

import (
	"github.com/shikaan/keydex/pkg/info"
	"github.com/spf13/cobra"
)

var Root = &cobra.Command{
	Use:   info.NAME,
	Short: "Manage KeePass databases from your terminal.",
	Long: info.NAME + ` is a command line utility to manage KeePass databases. It comes with
a simple, display-oriented editor inspired by the minimalism of GNU nano.

` + info.NAME + ` reads the following environment variables:

  - ` + ENV_PASSPHRASE + `
    When this variable is set, ` + info.NAME + ` will skip the password prompt. It can
    be replaced by utils such as 'autoexpect'.

  - ` + ENV_DATABASE + `
    Path to the *.kbdx database to unlock. Providing 'file' inline overrides
    this value.

  - ` + ENV_KEY + `
    Path to the optional *.key file used to unlock the database. The '--key'
    flag overrides this value.

All the entries are identified by a path-like reference like
/database/group1/../groupN/entry where 'database' is the database name,
'groupN' are the (nested) groups names, and 'entry' is the entry title.

Internally all the entries are referenced by a UUID, however ` + info.NAME + ` will read
the first occurrence of a reference in cases of conflicts. Writes are always
done via UUID and they are therefore conflict-safe.

Some commands use the system clipboard, in absence of which ` + info.NAME + ` will fail.`,
	Run: func(cmd *cobra.Command, args []string) {
		cmd.Help()
	},
	DisableAutoGenTag: true,
	Version:           info.VERSION,
}

func init() {
	Root.AddCommand(Copy)
	Root.AddCommand(List)
	Root.AddCommand(Open)
	Root.AddCommand(Create)
	Root.AddCommand(Diff)

	Copy.PersistentFlags().StringP("key", "k", "", "path to the key file to unlock the database")
	List.PersistentFlags().StringP("key", "k", "", "path to the key file to unlock the database")
	Open.PersistentFlags().StringP("key", "k", "", "path to the key file to unlock the database")

	Copy.Flags().StringP("field", "f", DEFAULT_FIELD, "field whose value will be copied")
	Open.Flags().Bool("read-only", false, "open "+info.NAME+" in read-only mode")
	Open.Flags().Duration("timeout", DEFAULT_TIMEOUT, "idle timeout, use 0 to disable")

	Diff.Flags().String("key-a", "", "path to the key file for the first archive")
	Diff.Flags().String("key-b", "", "path to the key file for the second archive")
}
