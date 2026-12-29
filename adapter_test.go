package main

import "testing"

func prepared(t *testing.T) (string, func(*watcher)) {
	t.Helper()
	d, err := prepareProgram(entriesHere)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.close)
	return d.path, func(w *watcher) { keepHistory(w, d) }
}
