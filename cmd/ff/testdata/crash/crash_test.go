// Package crash holds the tests of the crash safety experiment. Each one notes in
// a file when it starts and when it ends, which counts the executions that no
// worker lived to report.
package crash

import (
	"os"
	"testing"
	"time"
)

func note(t *testing.T, mark string) {
	path := os.Getenv("FLAKEFLEET_BENCH_LOG")
	if path == "" {
		return
	}
	// One small write in append mode does not mix with another process's.
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.WriteString(mark); err != nil {
		t.Fatal(err)
	}
}

func work(t *testing.T) {
	note(t, "s")
	time.Sleep(500 * time.Millisecond)
	note(t, "e")
}

func TestCrash01(t *testing.T) { work(t) }
func TestCrash02(t *testing.T) { work(t) }
func TestCrash03(t *testing.T) { work(t) }
func TestCrash04(t *testing.T) { work(t) }
func TestCrash05(t *testing.T) { work(t) }
func TestCrash06(t *testing.T) { work(t) }
func TestCrash07(t *testing.T) { work(t) }
func TestCrash08(t *testing.T) { work(t) }
func TestCrash09(t *testing.T) { work(t) }
func TestCrash10(t *testing.T) { work(t) }
func TestCrash11(t *testing.T) { work(t) }
func TestCrash12(t *testing.T) { work(t) }
func TestCrash13(t *testing.T) { work(t) }
func TestCrash14(t *testing.T) { work(t) }
func TestCrash15(t *testing.T) { work(t) }
func TestCrash16(t *testing.T) { work(t) }
func TestCrash17(t *testing.T) { work(t) }
func TestCrash18(t *testing.T) { work(t) }
func TestCrash19(t *testing.T) { work(t) }
func TestCrash20(t *testing.T) { work(t) }
