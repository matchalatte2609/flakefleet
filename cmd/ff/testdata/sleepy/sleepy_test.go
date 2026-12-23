// Package sleepy holds tests that each take a second, so that a worker can be
// stopped while it runs them.
package sleepy

import (
	"testing"
	"time"
)

func nap() { time.Sleep(time.Second) }

func TestNap01(_ *testing.T) { nap() }
func TestNap02(_ *testing.T) { nap() }
func TestNap03(_ *testing.T) { nap() }
func TestNap04(_ *testing.T) { nap() }
func TestNap05(_ *testing.T) { nap() }
func TestNap06(_ *testing.T) { nap() }
func TestNap07(_ *testing.T) { nap() }
func TestNap08(_ *testing.T) { nap() }
func TestNap09(_ *testing.T) { nap() }
func TestNap10(_ *testing.T) { nap() }
func TestNap11(_ *testing.T) { nap() }
func TestNap12(_ *testing.T) { nap() }
