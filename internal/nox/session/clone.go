package session

// CloneSession returns a deep-enough copy for in-memory graph/view/persist use.
func CloneSession(in *Session) *Session {
	if in == nil {
		return nil
	}
	cp := *in
	cp.Scope.Paths = append([]string(nil), in.Scope.Paths...)
	cp.Deps = append([]ID(nil), in.Deps...)
	cp.Children = append([]ID(nil), in.Children...)
	cp.Notes = append([]string(nil), in.Notes...)
	if in.Parent != nil {
		pid := *in.Parent
		cp.Parent = &pid
	}
	return &cp
}
