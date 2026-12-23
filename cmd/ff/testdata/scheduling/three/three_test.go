// Package three is a small stand-in for the mixed suite.
package three

import (
	"testing"
	"time"
)

func TestA(_ *testing.T) { time.Sleep(10 * time.Millisecond) }

func TestB(_ *testing.T) { time.Sleep(60 * time.Millisecond) }

func TestC(_ *testing.T) { time.Sleep(120 * time.Millisecond) }
