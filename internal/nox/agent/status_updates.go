package agent

func markTaskTreeStatusUpdate(lc *LocalContext) {
	if lc == nil {
		return
	}
	lc.StatusUpdates.TaskTree = true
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
