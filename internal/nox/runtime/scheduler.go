package runtime

type Scheduler struct {
	MaxAgents int
}

func NewScheduler(maxAgents int) *Scheduler {
	return &Scheduler{MaxAgents: maxAgents}
}

func (s *Scheduler) CanSpawn(currentRunning int) bool {
	if s == nil || s.MaxAgents <= 0 {
		return true
	}
	return currentRunning < s.MaxAgents
}
