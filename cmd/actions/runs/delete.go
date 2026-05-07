// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package runs

import (
	stdctx "context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"code.gitea.io/tea/cmd/flags"
	"code.gitea.io/tea/modules/config"
	"code.gitea.io/tea/modules/context"
	"code.gitea.io/tea/modules/httputil"

	"code.gitea.io/sdk/gitea"
	"github.com/urfave/cli/v3"
)

var CmdRunsDelete = cli.Command{
	Name:        "delete",
	Aliases:     []string{"remove", "rm", "cancel"},
	Usage:       "Delete a completed workflow run, or cancel a queued/running one",
	Description: "Delete a completed workflow run. For queued or running runs, call the workflow-run cancel API instead.",
	ArgsUsage:   "<run-id>",
	Action:      runRunsDelete,
	Flags: append([]cli.Flag{
		&cli.BoolFlag{
			Name:    "confirm",
			Aliases: []string{"y"},
			Usage:   "skip confirmation prompt",
		},
		&cli.BoolFlag{
			Name:  "all",
			Usage: "delete every workflow run in the repo (positional run-id ignored)",
		},
	}, flags.AllDefaultFlags...),
}

func runRunsDelete(ctx stdctx.Context, cmd *cli.Command) error {
	c, err := context.InitCommand(cmd)
	if err != nil {
		return err
	}
	if err := c.Ensure(context.CtxRequirement{RemoteRepo: true}); err != nil {
		return err
	}
	client := c.Login.Client()

	if cmd.Bool("all") {
		return runRunsDeleteAll(c.Login, client, c.Owner, c.Repo, cmd)
	}

	if cmd.Args().Len() == 0 {
		return fmt.Errorf("run ID is required (or pass --all)")
	}

	runIDStr := cmd.Args().First()
	runID, err := strconv.ParseInt(runIDStr, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid run ID: %s", runIDStr)
	}

	if !cmd.Bool("confirm") {
		fmt.Printf("Delete run %d? [y/N] ", runID)
		var response string
		fmt.Scanln(&response)
		if response != "y" && response != "Y" && response != "yes" {
			fmt.Println("Cancelled.")
			return nil
		}
	}

	return cancelOneRun(c.Login, client, c.Owner, c.Repo, runID)
}

func cancelOneRun(login *config.Login, client *gitea.Client, owner, repo string, runID int64) error {
	run, _, err := client.GetRepoActionRun(owner, repo, runID)
	if err != nil {
		return fmt.Errorf("failed to get run %d: %w", runID, err)
	}

	if runStatusIsDone(run.Status) {
		if _, err := client.DeleteRepoActionRun(owner, repo, runID); err != nil {
			return fmt.Errorf("failed to delete run %d: %w", runID, err)
		}
		fmt.Printf("Run %d deleted\n", runID)
		return nil
	}

	if err := cancelRepoActionRun(login, owner, repo, runID); err != nil {
		return fmt.Errorf("failed to cancel run %d: %w", runID, err)
	}
	fmt.Printf("Run %d cancelled\n", runID)
	return nil
}

func runRunsDeleteAll(login *config.Login, client *gitea.Client, owner, repo string, cmd *cli.Command) error {
	all, err := listAllRuns(client, owner, repo)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		fmt.Println("No runs to delete.")
		return nil
	}

	if !cmd.Bool("confirm") {
		fmt.Printf("Delete %d workflow runs across this repo? [y/N] ", len(all))
		var response string
		fmt.Scanln(&response)
		if response != "y" && response != "Y" && response != "yes" {
			fmt.Println("Cancelled.")
			return nil
		}
	}

	deleted := 0
	cancelled := 0
	for _, r := range all {
		if runStatusIsDone(r.Status) {
			if _, err := client.DeleteRepoActionRun(owner, repo, r.ID); err != nil {
				fmt.Printf("warning: delete run %d: %v\n", r.ID, err)
				continue
			}
			deleted++
			continue
		}
		if err := cancelRepoActionRun(login, owner, repo, r.ID); err != nil {
			fmt.Printf("warning: cancel run %d: %v\n", r.ID, err)
			continue
		}
		cancelled++
	}

	fmt.Printf("Deleted %d completed runs.\n", deleted)
	fmt.Printf("Cancelled %d queued or running runs.\n", cancelled)
	return nil
}

// listAllRuns returns every workflow run in the repo, paginating
// until exhausted.
func listAllRuns(client *gitea.Client, owner, repo string) ([]*gitea.ActionWorkflowRun, error) {
	const pageSize = 50
	out := []*gitea.ActionWorkflowRun{}
	page := 1
	for {
		runs, _, err := client.ListRepoActionRuns(owner, repo, gitea.ListRepoActionRunsOptions{
			ListOptions: gitea.ListOptions{Page: page, PageSize: pageSize},
		})
		if err != nil {
			return nil, fmt.Errorf("list runs page %d: %w", page, err)
		}
		if runs == nil || len(runs.WorkflowRuns) == 0 {
			break
		}
		out = append(out, runs.WorkflowRuns...)
		if len(runs.WorkflowRuns) < pageSize {
			break
		}
		page++
	}
	return out, nil
}

func runStatusIsDone(status string) bool {
	switch status {
	case "success", "failure", "cancelled", "skipped":
		return true
	default:
		return false
	}
}

func cancelRepoActionRun(login *config.Login, owner, repo string, runID int64) error {
	if login == nil {
		return fmt.Errorf("login is required")
	}

	httpClient := &http.Client{}
	if login.Insecure {
		httpClient.Transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		}
	}

	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/v1/repos/%s/%s/actions/runs/%d/cancel", strings.TrimRight(login.URL, "/"), owner, repo, runID), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+login.GetAccessToken())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", httputil.UserAgent())

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent {
		return nil
	}

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if len(body) > 0 {
		return fmt.Errorf("unexpected status %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return fmt.Errorf("unexpected status %s", resp.Status)
}
