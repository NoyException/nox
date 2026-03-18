package agent

func reply(body string) string {
	return "<reply>\n" + body + "\n</reply>"
}
