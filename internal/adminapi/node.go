package adminapi

// WithRestart serves POST /v1/node/restart: the node stops gracefully and starts
// again, its agents kept running (ADR-0051). restart only asks; the node stops
// after the answer is sent.
func WithRestart(restart func()) Option { return func(s *Server) { s.restart = restart } }

// WithRestartCheck makes a restart pass check first; a check that fails
// refuses the restart with its reason, and the node keeps running.
func WithRestartCheck(check func() error) Option { return func(s *Server) { s.restartCheck = check } }
