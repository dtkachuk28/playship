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
  playship edits validate --edit "$EDIT"
  playship edits commit --edit "$EDIT" --confirm

Google Play allows one open edit per account: opening a new edit (which
commands without --edit do) invalidates the previous one, as does any
change made in Play Console.`)
	cmd.AddCommand(newEditsCreateCmd(a), newEditsGetCmd(a), newEditsValidateCmd(a), newEditsCommitCmd(a), newEditsDeleteCmd(a))
	return cmd
}

func requireEdit(id string) error {
	if id == "" {
		return usagef("--edit is required")
	}
	return nil
}

func newEditsCreateCmd(a *app) *cobra.Command {
	return &cobra.Command{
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
}

func newEditsGetCmd(a *app) *cobra.Command {
	var editID string
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show an edit and when it expires",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireEdit(editID); err != nil {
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
	cmd.Flags().StringVar(&editID, "edit", "", "edit ID")
	return cmd
}

func newEditsValidateCmd(a *app) *cobra.Command {
	var editID string
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Check that an edit can be committed",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireEdit(editID); err != nil {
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
	cmd.Flags().StringVar(&editID, "edit", "", "edit ID")
	return cmd
}

func newEditsCommitCmd(a *app) *cobra.Command {
	var editID string
	var confirm bool
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "commit",
		Short: "Commit an edit, making its changes live",
		Long: `Commit an edit. Its changes go live, or enter review, as soon as the
commit succeeds. Requires --confirm.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireEdit(editID); err != nil {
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
	cmd.Flags().StringVar(&editID, "edit", "", "edit ID")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "commit the edit")
	flags.registerCommit(cmd)
	return cmd
}

func newEditsDeleteCmd(a *app) *cobra.Command {
	var editID string
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Abandon an edit and discard its changes",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireEdit(editID); err != nil {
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
	cmd.Flags().StringVar(&editID, "edit", "", "edit ID")
	return cmd
}
