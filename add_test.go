package main

import (
	"reflect"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/drselump14/qkal/parse"
	"github.com/drselump14/qkal/quickadd"
)

func TestAddFlags(t *testing.T) {
	cals := []string{"home", "work"}
	o, rest, err := addFlags([]string{"--text", " -x 3pm ", "--cal", "work", "--status", "check"}, cals)
	if err != nil || len(rest) != 0 || o.Initial != "-x 3pm" || o.Default != "work" || o.Status != "check" {
		t.Fatalf("%+v %v %v", o, rest, err)
	}
	o, rest, err = addFlags([]string{"--cal", "nope", "-n", "gym", "--text"}, cals)
	if err != nil || o.Default != "" || !reflect.DeepEqual(rest, []string{"-n", "gym", "--text"}) {
		t.Fatalf("%+v %v %v", o, rest, err)
	}
	if _, _, err := addFlags([]string{"--text"}, cals); err == nil {
		t.Fatal("no value")
	}
}

func TestAddOnce(t *testing.T) {
	m := model{addSession: true, addOnce: true, qaVerb: "added", mode: modeQuick}
	if m.finishOnce() != addCancelled {
		t.Fatal("not added: cancelled")
	}
	next, cmd := m.updateQuick(quickadd.SavedMsg{Ev: &parse.Event{Title: "x"}})
	if cmd == nil || next.(model).addedOnce != "x" {
		t.Fatalf("added %q", next.(model).addedOnce)
	}
	if _, quit := cmd().(tea.QuitMsg); !quit {
		t.Fatal("stays open")
	}
}
