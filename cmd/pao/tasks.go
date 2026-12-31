package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// TasksCmd groups the commands on tasks, the units of work pao dispatches.
type TasksCmd struct {
	List     TasksListCmd     `cmd:"" help:"List the tasks, newest first."`
	Show     TasksShowCmd     `cmd:"" help:"Show one task."`
	Create   TasksCreateCmd   `cmd:"" help:"Create a task, owned by the operator."`
	Cancel   TasksCancelCmd   `cmd:"" help:"Cancel a task that is not over."`
	Dismiss  TasksDismissCmd  `cmd:"" help:"Remove a task from Needs attention."`
	Resume   TasksResumeCmd   `cmd:"" help:"Make a paused task open again, once its owner holds its tags."`
	Comment  TasksCommentCmd  `cmd:"" help:"Comment on a task that is not over; its assignee is told."`
	Edit     TasksEditCmd     `cmd:"" help:"Edit a task's title, description, definition of done or how."`
	Release  TasksReleaseCmd  `cmd:"" help:"Take a task back from its assignee, to be dispatched afresh."`
	Accept   TasksAcceptCmd   `cmd:"" help:"Accept a task as it stands, its text and comments, so its runs are under standing authorization again."`
	Reject   TasksRejectCmd   `cmd:"" help:"Reject a task you have not accepted, in place of accepting it: it is canceled and never run."`
	Priority TasksPriorityCmd `cmd:"" help:"Change a task's priority, waiting or worked; it takes effect at the next dispatch."`
	Promote  TasksPromoteCmd  `cmd:"" help:"Promote a draft into an open task, to be dispatched."`
}

// TasksPromoteCmd promotes a draft as the operator.
type TasksPromoteCmd struct {
	NodeFlags
	ID string `arg:"" help:"The draft's id."`
}

// Run implements tasks promote.
func (c TasksPromoteCmd) Run() error { return c.run(os.Stdout) }

func (c TasksPromoteCmd) run(w io.Writer) error {
	return c.taskAct(w, func(cl *client.Client) (apitypes.TaskJSON, error) {
		ctx, cancel := opCtx()
		defer cancel()
		return cl.PromoteTask(ctx, c.ID)
	})
}

// TasksPriorityCmd changes a task's priority as the operator.
type TasksPriorityCmd struct {
	NodeFlags
	ID       string `arg:"" help:"The task's id."`
	Priority string `arg:"" help:"One of the node's priorities."`
}

// Run implements tasks priority.
func (c TasksPriorityCmd) Run() error { return c.run(os.Stdout) }

func (c TasksPriorityCmd) run(w io.Writer) error {
	return c.taskAct(w, func(cl *client.Client) (apitypes.TaskJSON, error) {
		ctx, cancel := opCtx()
		defer cancel()
		return cl.SetTaskPriority(ctx, c.ID, c.Priority)
	})
}

// TasksCommentCmd comments on a task as the operator.
type TasksCommentCmd struct {
	NodeFlags
	ID      string `arg:"" help:"The task's id."`
	Comment string `arg:"" help:"The comment."`
}

// Run implements tasks comment.
func (c TasksCommentCmd) Run() error { return c.run(os.Stdout) }

func (c TasksCommentCmd) run(w io.Writer) error {
	return c.taskAct(w, func(cl *client.Client) (apitypes.TaskJSON, error) {
		ctx, cancel := opCtx()
		defer cancel()
		return cl.CommentTask(ctx, c.ID, c.Comment)
	})
}

// TasksEditCmd edits a task's text as the operator: each flag given replaces
// that field.
type TasksEditCmd struct {
	NodeFlags
	ID          string   `arg:"" help:"The task's id."`
	Title       *string  `help:"The new title."`
	Description *string  `help:"The new description."`
	Done        *string  `help:"The new definition of done."`
	How         *string  `help:"The new how."`
	Profile     *string  `help:"Runtime profile name for this task."`
	Tag         []string `help:"A draft's tag, the tags given replacing its own. Repeat for more."`
}

// Run implements tasks edit.
func (c TasksEditCmd) Run() error { return c.run(os.Stdout) }

func (c TasksEditCmd) run(w io.Writer) error {
	return c.taskAct(w, func(cl *client.Client) (apitypes.TaskJSON, error) {
		ctx, cancel := opCtx()
		defer cancel()
		e := apitypes.EditTaskJSON{Profile: c.Profile, Title: c.Title, Description: c.Description, Done: c.Done, How: c.How}
		if len(c.Tag) > 0 {
			e.Tags = &c.Tag
		}
		return cl.EditTask(ctx, c.ID, e)
	})
}

// TasksReleaseCmd releases a task from its assignee as the operator.
type TasksReleaseCmd struct {
	NodeFlags
	ID     string `arg:"" help:"The task's id."`
	Reason string `help:"Why it is released."`
}

// Run implements tasks release.
func (c TasksReleaseCmd) Run() error { return c.run(os.Stdout) }

func (c TasksReleaseCmd) run(w io.Writer) error {
	return c.taskAct(w, func(cl *client.Client) (apitypes.TaskJSON, error) {
		ctx, cancel := opCtx()
		defer cancel()
		return cl.ReleaseTask(ctx, c.ID, c.Reason)
	})
}

// TasksAcceptCmd accepts a task as it stands, as the operator.
type TasksAcceptCmd struct {
	NodeFlags
	ID string `arg:"" help:"The task's id."`
}

// Run implements tasks accept.
func (c TasksAcceptCmd) Run() error { return c.run(os.Stdout) }

func (c TasksAcceptCmd) run(w io.Writer) error {
	return c.taskAct(w, func(cl *client.Client) (apitypes.TaskJSON, error) {
		ctx, cancel := opCtx()
		defer cancel()
		return cl.AcceptTask(ctx, c.ID)
	})
}

// TasksRejectCmd rejects a task the operator has not accepted, canceling it.
type TasksRejectCmd struct {
	NodeFlags
	ID     string `arg:"" help:"The task's id."`
	Reason string `help:"Why it is rejected."`
}

// Run implements tasks reject.
func (c TasksRejectCmd) Run() error { return c.run(os.Stdout) }

func (c TasksRejectCmd) run(w io.Writer) error {
	return c.taskAct(w, func(cl *client.Client) (apitypes.TaskJSON, error) {
		ctx, cancel := opCtx()
		defer cancel()
		return cl.RejectTask(ctx, c.ID, c.Reason)
	})
}

// TasksResumeCmd resumes a paused task as the operator.
type TasksResumeCmd struct {
	NodeFlags
	ID string `arg:"" help:"The task's id."`
}

// Run implements tasks resume.
func (c TasksResumeCmd) Run() error { return c.run(os.Stdout) }

func (c TasksResumeCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	t, err := cl.ResumeTask(ctx, c.ID)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s %s\n", t.ID, t.Status)
	return err
}

// TasksDismissCmd dismisses a task needing attention as the operator.
type TasksDismissCmd struct {
	NodeFlags
	ID string `arg:"" help:"The task's id."`
}

// Run implements tasks dismiss.
func (c TasksDismissCmd) Run() error { return c.run(os.Stdout) }

func (c TasksDismissCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	t, err := cl.DismissTask(ctx, c.ID)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s %s, dismissed\n", t.ID, t.Status)
	return err
}

// TasksCancelCmd cancels a task as the operator.
type TasksCancelCmd struct {
	NodeFlags
	ID     string `arg:"" help:"The task's id."`
	Reason string `help:"Why it is canceled."`
}

// Run implements tasks cancel.
func (c TasksCancelCmd) Run() error { return c.run(os.Stdout) }

func (c TasksCancelCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	t, err := cl.CancelTask(ctx, c.ID, c.Reason)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s %s\n", t.ID, t.Status)
	return err
}

// TasksListCmd lists the tasks.
type TasksListCmd struct{ NodeFlags }

// Run implements tasks list.
func (c TasksListCmd) Run() error { return c.run(os.Stdout) }

func (c TasksListCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	ts, err := cl.Tasks(ctx)
	if err != nil {
		return err
	}
	if len(ts) == 0 {
		_, err := fmt.Fprintln(w, "no tasks")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, t := range ts {
		assignee := t.Assignee
		if assignee == "" {
			assignee = "-"
		}
		status := string(t.Status)
		if t.Interrupted {
			status += " (interrupted)"
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", t.ID, t.Folder, status, strings.Join(t.Tags, ","), assignee, t.Title); err != nil {
			return err
		}
	}
	return tw.Flush()
}

// TasksShowCmd shows one task.
type TasksShowCmd struct {
	NodeFlags
	ID string `arg:"" help:"The task's id."`
}

// Run implements tasks show.
func (c TasksShowCmd) Run() error { return c.run(os.Stdout) }

func (c TasksShowCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	t, err := cl.Task(ctx, c.ID)
	if err != nil {
		return err
	}
	return printTask(w, t)
}

func printTask(w io.Writer, t apitypes.TaskJSON) error {
	var b strings.Builder
	line := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%-12s %s\n", k+":", v)
		}
	}
	line("id", t.ID)
	line("title", t.Title)
	line("status", string(t.Status))
	if t.Interrupted {
		line("turn", "interrupted; check completed work before retrying")
	}
	line("folder", t.Folder)
	line("profile", t.Profile)
	line("tags", strings.Join(t.Tags, ", "))
	line("owner", t.Owner)
	line("made by", t.Maker)
	line("assignee", t.Assignee)
	line("launch to", t.OutputChannel)
	line("parent", t.Parent)
	line("how", t.How)
	line("tools", strings.Join(t.Attachments.Tools, ", "))
	line("scripts", strings.Join(t.Attachments.Scripts, ", "))
	line("secret", t.Attachments.Secret)
	line("checkout", t.Attachments.Checkout)
	if t.StillAsk {
		line("still ask", "yes, every call goes to the gate")
	}
	if t.Unaccepted {
		if t.AwaitsAcceptance {
			line("unaccepted", fmt.Sprintf("no one has read it; it is not dispatched until you accept it (pao tasks accept %s), or reject it to cancel it (pao tasks reject %s)", t.ID, t.ID))
		} else {
			line("unaccepted", fmt.Sprintf("it holds text you have not accepted; its runs go to the gate until you accept it (pao tasks accept %s), or reject it to cancel it (pao tasks reject %s)", t.ID, t.ID))
		}
	}
	if t.Released {
		line("released", "yes, open again once its one-off is removed")
	}
	line("created", t.Created.Format(time.RFC3339))
	line("updated", t.Updated.Format(time.RFC3339))
	fmt.Fprintf(&b, "\n%s\n\ndone when: %s\n", t.Description, t.Done)
	if len(t.Log) > 0 || t.Dropped > 0 {
		b.WriteString("\nlog:\n")
		if t.Dropped > 0 {
			fmt.Fprintf(&b, "  (%d earlier entries let go)\n", t.Dropped)
		}
		for _, e := range t.Log {
			what := e.Kind
			switch e.Kind {
			case task.EntryStatus:
				what = "status " + string(e.Status)
			case task.EntryEdit:
				what = "edited " + e.Field + ", which was"
			}
			fmt.Fprintf(&b, "  %s  %s  %s", e.At.Format(time.RFC3339), e.By, what)
			if e.Text != "" {
				fmt.Fprintf(&b, ": %s", e.Text)
			}
			b.WriteString("\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// TasksCreateCmd creates a task as the operator.
type TasksCreateCmd struct {
	Channel string `help:"Send a dedicated one-off's output to this channel at launch."`
	NodeFlags
	Title       string   `help:"A short one-line name; required but on a draft, whose title is otherwise its description's first line."`
	Description string   `required:"" help:"What to do."`
	Done        string   `help:"The definition of done; required but on a draft."`
	Profile     string   `help:"Runtime profile name for this task."`
	Tag         []string `help:"A tag of the agents that may run it; required but on a draft. Repeat for more."`
	How         string   `help:"The skill, tool or template it is done with."`
	Parent      string   `help:"The task this one is created from."`
	Tool        []string `help:"A tool it uses. Repeat for more."`
	Script      []string `help:"A script it runs. Repeat for more."`
	Secret      string   `help:"The name of a secret the run needs, never its value."`
	Checkout    string   `help:"A ref of the profile's repository the one-off's working directory checks out: a pull request's head (pull/<n>/head), a branch, a tag or a commit. The task then runs only on an agent started for it."`
	StillAsk    bool     `help:"Ask before its calls even where it would run unattended."`
	Priority    string   `help:"One of the node's priorities; the node's default when left out."`
	Draft       bool     `help:"Record it as a draft, never dispatched until it is promoted (pao tasks promote)."`
}

// Run implements tasks create.
func (c TasksCreateCmd) Run() error { return c.run(os.Stdout) }

func (c TasksCreateCmd) run(w io.Writer) error {
	if !c.Draft {
		var missing []string
		if c.Title == "" {
			missing = append(missing, "--title")
		}
		if c.Done == "" {
			missing = append(missing, "--done")
		}
		if len(c.Tag) == 0 {
			missing = append(missing, "--tag")
		}
		if len(missing) > 0 {
			return fmt.Errorf("missing %s. Supply the missing flags or use --draft", strings.Join(missing, ", "))
		}
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	t, err := cl.CreateTask(ctx, apitypes.NewTaskJSON{
		Title: c.Title, Description: c.Description, Done: c.Done, Profile: c.Profile, Tags: c.Tag, How: c.How, Parent: c.Parent,
		Attachments: task.Attachments{Tools: c.Tool, Scripts: c.Script, Secret: c.Secret, Checkout: c.Checkout}, StillAsk: c.StillAsk,
		Priority: c.Priority, Draft: c.Draft, OutputChannel: c.Channel,
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, t.ID)
	return err
}

// taskAct runs an act on one task as the operator and prints its id and status.
func (f NodeFlags) taskAct(w io.Writer, do func(*client.Client) (apitypes.TaskJSON, error)) error {
	cl, err := f.client()
	if err != nil {
		return err
	}
	t, err := do(cl)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s %s\n", t.ID, t.Status)
	return err
}
