package cli

import (
	"github.com/spf13/cobra"
)

func newEditsCmd(a *app) *cobra.Command {
	cmd := group("edits", "Work with edits, Google Play's change transactions",
		`Every change to an app's releases or store listing happens inside an edit:
open an edit, stage changes in it, then commit. Nothing is live until the
commit.

Most playship commands manage a temporary edit for you. Use these commands
with --edit on other commands when you want several changes to go live
together:

  EDIT=$(playship edits create | jq -r .id)
  playship bundles upload --aab app.aab --edit "$EDIT"
  playship listings update --language en-US --title "New title" --edit "$EDIT"
  playship edits validate "$EDIT"
  playship edits commit "$EDIT" --confirm

The edits commands take the edit ID as their argument or with --edit. To
abandon the edit instead of committing it:

  playship edits delete "$EDIT"

Opening, validating and deleting an edit change nothing on Google Play, so
they need no --confirm.

Google Play allows one open edit per account: opening a new edit (which
commands without --edit do) invalidates the previous one, as does any
change made in Play Console.`)
	cmd.AddCommand(newEditsCreateCmd(a), newEditsGetCmd(a), newEditsValidateCmd(a), newEditsCommitCmd(a), newEditsDeleteCmd(a))
	return cmd
}

// editIDArgs lets an edits command take the edit ID as its one argument,
// as well as with --edit: `edits create` prints the ID, and passing it
// straight on is the natural next step.
func editIDArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 1 {
		return usagef("%q takes one edit ID, got %d arguments", cmd.CommandPath(), len(args))
	}
	return nil
}

// resolveEditID returns the edit ID given as an argument or with --edit.
func resolveEditID(flag string, args []string) (string, error) {
	var arg string
	if len(args) > 0 {
		arg = args[0]
	}
	switch {
	case arg != "" && flag != "" && arg != flag:
		return "", usagef("two edit IDs given, %q and --edit %q; pass one", arg, flag)
	case arg != "":
		return arg, nil
	case flag != "":
		return flag, nil
	}
	return "", usagef("an edit ID is required: pass it as an argument or with --edit")
}

// ignoreConfirm accepts --confirm on a command that changes nothing on
// Google Play, so that the same habit works with every route to an edit:
// `playship api` sends these requests without --confirm too.
func ignoreConfirm(cmd *cobra.Command) {
	var ignored bool
	cmd.Flags().BoolVar(&ignored, "confirm", false, "accepted and ignored: this changes nothing on Google Play")
	_ = cmd.Flags().MarkHidden("confirm")
}

func newEditsCreateCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Open a new edit",
		Long:  "Open a new edit. This invalidates any edit this account already has open.",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			_, raw, err := c.InsertEdit(cmd.Context(), pkg)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	ignoreConfirm(cmd)
	return cmd
}

func newEditsGetCmd(a *app) *cobra.Command {
	var editFlag string
	cmd := &cobra.Command{
		Use:   "get [<edit>]",
		Short: "Show an edit and when it expires",
		Args:  editIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			editID, err := resolveEditID(editFlag, args)
			if err != nil {
				return err
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.GetEdit(cmd.Context(), pkg, editID)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	cmd.Flags().StringVar(&editFlag, "edit", "", "edit ID (or pass it as the argument)")
	return cmd
}

func newEditsValidateCmd(a *app) *cobra.Command {
	var editFlag string
	cmd := &cobra.Command{
		Use:   "validate [<edit>]",
		Short: "Check that an edit can be committed",
		Args:  editIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			editID, err := resolveEditID(editFlag, args)
			if err != nil {
				return err
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.ValidateEdit(cmd.Context(), pkg, editID)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	cmd.Flags().StringVar(&editFlag, "edit", "", "edit ID (or pass it as the argument)")
	ignoreConfirm(cmd)
	return cmd
}

func newEditsCommitCmd(a *app) *cobra.Command {
	var editFlag string
	var confirm bool
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "commit [<edit>]",
		Short: "Commit an edit, making its changes live",
		Long: `Commit an edit. Its changes go live, or enter review, as soon as the
commit succeeds. Requires --confirm.`,
		Args: editIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			editID, err := resolveEditID(editFlag, args)
			if err != nil {
				return err
			}
			if !confirm {
				return usagef("committing makes the edit's changes live on Google Play; pass --confirm to proceed")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.CommitEdit(cmd.Context(), pkg, editID, flags.commitOptions())
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	cmd.Flags().StringVar(&editFlag, "edit", "", "edit ID (or pass it as the argument)")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "commit the edit")
	flags.registerCommit(cmd)
	return cmd
}

func newEditsDeleteCmd(a *app) *cobra.Command {
	var editFlag string
	cmd := &cobra.Command{
		Use:   "delete [<edit>]",
		Short: "Abandon an edit and discard its changes",
		Args:  editIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			editID, err := resolveEditID(editFlag, args)
			if err != nil {
				return err
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.DeleteEdit(cmd.Context(), pkg, editID); err != nil {
				return err
			}
			return a.printValue(map[string]any{"id": editID, "deleted": true}, nil)
		},
	}
	cmd.Flags().StringVar(&editFlag, "edit", "", "edit ID (or pass it as the argument)")
	ignoreConfirm(cmd)
	return cmd
}
