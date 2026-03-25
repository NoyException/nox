package agent

func markSessionTreeStatusUpdate(lc *LocalContext) {
	if lc == nil {
		return
	}
	lc.StatusUpdates.Sessions = true
}

func markDurableStatusUpdate(lc *LocalContext) {
	if lc == nil {
		return
	}
	lc.StatusUpdates.Durable = true
}

func markPlanStatusUpdate(lc *LocalContext) {
	if lc == nil {
		return
	}
	lc.StatusUpdates.Plan = true
}
