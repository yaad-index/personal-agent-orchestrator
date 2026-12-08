package mcpsrv

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// Files are an agent's own files, in its working directory and its inbox
// (ADR-0086): the only files pao's file tools touch. The node decides what
// who owns; this package never does.
type Files interface {
	// Owns reports whether path is a file who owns.
	Owns(who access.Subject, path string) bool
	// Copy copies the file from to a new file to.
	Copy(ctx context.Context, who access.Subject, from, to string) error
	// Move moves the file from to a new file to.
	Move(ctx context.Context, who access.Subject, from, to string) error
	// Remove removes the file path.
	Remove(ctx context.Context, who access.Subject, path string) error
}

// WithFiles offers the file tools to every agent but the governor, whose tools
// are only those its needs match.
func WithFiles(f Files) Option { return func(s *Server) { s.files = f } }

// The file tools.
const (
	ToolCopyFile   = "copy_file"
	ToolMoveFile   = "move_file"
	ToolRemoveFile = "remove_file"
)

// FileTools are the names of the file tools.
var FileTools = []string{ToolCopyFile, ToolMoveFile, ToolRemoveFile}

// ErrNotOwned is a file tool's refusal of a path that is not one of the
// caller's own files. It is never asked about: the shell is the way to it.
var ErrNotOwned = errors.New("not a file of your own working directory or inbox")

type copyFileInput struct {
	From string `json:"from" jsonschema:"the absolute path of the file to copy"`
	To   string `json:"to" jsonschema:"the absolute path of the new file; it must not exist yet, and directories missing on the way are made"`
}

type removeFileInput struct {
	Path string `json:"path" jsonschema:"the absolute path of the file to remove"`
}

type fileOutput struct {
	Path string `json:"path"`
}

const fileToolsNote = " Only your own files: those in your working directory and in your inbox, where pao keeps what is sent to you, never in .git or your backend's own directory. It runs unasked, and anything else is refused, not asked: use your shell for that."

func (s *Server) addFileTools(srv *mcp.Server) {
	notDestructive, destructive := false, true
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolCopyFile,
		Description: "Copy one file, any content, to a new file: an attachment from your inbox into your working directory, say." + fileToolsNote,
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.copyFile)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolMoveFile,
		Description: "Move one file, any content, to a new path." + fileToolsNote,
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	}, s.moveFile)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolRemoveFile,
		Description: "Remove one file." + fileToolsNote,
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	}, s.removeFile)
}

func (s *Server) copyFile(ctx context.Context, req *mcp.CallToolRequest, in copyFileInput) (*mcp.CallToolResult, fileOutput, error) {
	who := subject(req)
	if err := s.mayTouch(ctx, who, ToolCopyFile, in, in.From, in.To); err != nil {
		return nil, fileOutput{}, err
	}
	if err := s.files.Copy(ctx, who, in.From, in.To); err != nil {
		return nil, fileOutput{}, err
	}
	return nil, fileOutput{Path: in.To}, nil
}

func (s *Server) moveFile(ctx context.Context, req *mcp.CallToolRequest, in copyFileInput) (*mcp.CallToolResult, fileOutput, error) {
	who := subject(req)
	if err := s.mayTouch(ctx, who, ToolMoveFile, in, in.From, in.To); err != nil {
		return nil, fileOutput{}, err
	}
	if err := s.files.Move(ctx, who, in.From, in.To); err != nil {
		return nil, fileOutput{}, err
	}
	return nil, fileOutput{Path: in.To}, nil
}

func (s *Server) removeFile(ctx context.Context, req *mcp.CallToolRequest, in removeFileInput) (*mcp.CallToolResult, fileOutput, error) {
	who := subject(req)
	if err := s.mayTouch(ctx, who, ToolRemoveFile, in, in.Path); err != nil {
		return nil, fileOutput{}, err
	}
	if err := s.files.Remove(ctx, who, in.Path); err != nil {
		return nil, fileOutput{}, err
	}
	return nil, fileOutput(in), nil
}

// mayTouch refuses a path that is not one of who's own files, and then puts
// the call to the gate, whose deny and ask rules still come first.
func (s *Server) mayTouch(ctx context.Context, who access.Subject, tool string, input any, paths ...string) error {
	for _, p := range paths {
		if p == "" {
			return errors.New("a path is required")
		}
		if !s.files.Owns(who, p) {
			return fmt.Errorf("%s: %w", p, ErrNotOwned)
		}
	}
	return s.approveWith(ctx, who, ProxiedAction(tool), input, "")
}
