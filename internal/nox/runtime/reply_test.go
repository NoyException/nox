package runtime_test

func reply(body string) string {
	return "<reply>\n" + body + "\n</reply>"
}
