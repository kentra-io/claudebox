package cmd

import (
	"fmt"
	"os"

	"kentra.io/claudebox/internal/docker"
)

// ExecArgs holds parsed arguments for the exec command.
type ExecArgs struct {
	Box     string
	Workdir string
	Env     []string // "KEY=VAL" pairs, in order
	Command []string
}

// ParseExecArgs parses `cb exec [--workdir <path>] [-e KEY=VAL ...] <box> <command> [args...]`.
// Flags may appear before or after <box>; parsing stops treating things as flags
// once the box and at least one command token have been consumed, since command
// arguments (e.g. "claude -p ... --output-format stream-json") must be passed
// through untouched.
func ParseExecArgs(args []string) (ExecArgs, error) {
	var out ExecArgs
	i := 0

	// First pass: consume cb-exec's own flags and the <box> positional.
	// Everything after <box> is the command and its args, passed through verbatim.
	for i < len(args) {
		a := args[i]
		switch {
		case a == "--workdir":
			if i+1 >= len(args) {
				return out, fmt.Errorf("--workdir requires a value")
			}
			out.Workdir = args[i+1]
			i += 2
		case a == "-e":
			if i+1 >= len(args) {
				return out, fmt.Errorf("-e requires a value (KEY=VAL)")
			}
			out.Env = append(out.Env, args[i+1])
			i += 2
		case a == "--":
			i++
			goto positional
		default:
			goto positional
		}
	}

positional:
	if i >= len(args) {
		return out, fmt.Errorf("missing <box> argument")
	}
	out.Box = args[i]
	i++

	if i >= len(args) {
		return out, fmt.Errorf("missing <command> to run in %s", out.Box)
	}
	out.Command = args[i:]

	return out, nil
}

// ExecCommand runs a non-interactive command in an already-running box and
// streams its stdio through unmodified, propagating the child's exit code.
// An optional getenv function can be passed for testing; defaults to os.Getenv.
func ExecCommand(cmd docker.Commander, args ExecArgs) int {
	if !docker.IsRunning(cmd, args.Box) {
		fmt.Fprintf(os.Stderr, "Container %s is not running. Run \"cb run\" first.\n", args.Box)
		return 1
	}

	dockerArgs := []string{"exec", "-i"}
	if args.Workdir != "" {
		dockerArgs = append(dockerArgs, "-w", args.Workdir)
	}
	for _, kv := range args.Env {
		dockerArgs = append(dockerArgs, "-e", kv)
	}
	dockerArgs = append(dockerArgs, args.Box)
	dockerArgs = append(dockerArgs, args.Command...)

	return cmd.RunInteractive("docker", dockerArgs...)
}
