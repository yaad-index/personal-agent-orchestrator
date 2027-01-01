package main

import (
	"errors"
	"os"

	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
)

// EgressExecCmd runs a command whose only way out is the egress proxy
// (ADR-0049). The node daemon makes it a task-agent's pane command; it is not
// meant to be typed.
type EgressExecCmd struct {
	PrivateHome string   `help:"Masked home to back with the private session directory."`
	Socket      string   `required:"" help:"The egress proxy's socket."`
	Tmp         string   `help:"A host directory mounted over /tmp."`
	ShmSize     int64    `name:"shm-size" help:"Size in bytes of a private tmpfs over /dev/shm."`
	Mask        []string `sep:"none" help:"A host path the command does not see; repeat for more."`
	Keep        []string `sep:"none" help:"A path kept visible inside a masked one; repeat for more."`
	ReadOnly    []string `name:"read-only" sep:"none" help:"A path kept visible but not writable; repeat for more."`
	Hide        []string `sep:"none" help:"A path hidden after the kept ones are put back, even inside one; repeat for more."`
	Place       []string `sep:"none" help:"A host path put, read-only, at another path inside, as from=at; repeat for more."`
	PlaceRW     []string `name:"place-rw" sep:"none" help:"A host path put, writable, at another path inside, as from=at; repeat for more."`
	Policy      string   `help:"A read-only policy directory placed at a missing path under /etc, as from=at."`
	Forward     []string `sep:"none" help:"A loopback address inside carried to a host socket, as addr=socket; repeat for more."`
	PidFile     string   `name:"pid-file" help:"Where to write the pid of the namespaces' first process."`
	Command     []string `arg:"" passthrough:"" help:"The command and its arguments."`
}

// Run implements egress-exec. It exits with the command's status.
func (c EgressExecCmd) Run() error {
	command := c.Command
	if len(command) > 0 && command[0] == "--" {
		command = command[1:]
	}
	if len(command) == 0 {
		return errors.New("egress-exec: no command")
	}
	spec := confine.Spec{Home: c.PrivateHome, Socket: c.Socket, Tmp: c.Tmp, ShmSize: c.ShmSize, Mask: c.Mask, Keep: c.Keep, ReadOnly: c.ReadOnly, Hide: c.Hide, PidFile: c.PidFile, Command: command}
	for _, v := range c.Place {
		pl, err := confine.ParsePlace(v)
		if err != nil {
			return err
		}
		spec.Places = append(spec.Places, pl)
	}
	for _, v := range c.PlaceRW {
		pl, err := confine.ParsePlace(v)
		if err != nil {
			return err
		}
		pl.Write = true
		spec.Places = append(spec.Places, pl)
	}
	if c.Policy != "" {
		pl, err := confine.ParsePlace(c.Policy)
		if err != nil {
			return err
		}
		spec.Policy = &pl
	}
	for _, f := range c.Forward {
		fw, err := confine.ParseForward(f)
		if err != nil {
			return err
		}
		spec.Forwards = append(spec.Forwards, fw)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	code, err := confine.Run(self, spec)
	if err != nil {
		return err
	}
	os.Exit(code)
	return nil
}
