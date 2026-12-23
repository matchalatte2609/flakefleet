// Package cpu holds the tests of the scaling experiment that keep one core busy.
package cpu

import (
	"crypto/sha256"
	"testing"
)

// rounds is a fixed amount of work, so that tests which have to share a core
// take longer. It was about 200 ms on one core of an Apple M3 Pro.
const rounds = 4_500_000

func work(t *testing.T) {
	var sum [sha256.Size]byte
	for range rounds {
		sum = sha256.Sum256(sum[:])
	}
	// Uses the result, so that the loop cannot be optimized away.
	if sum == ([sha256.Size]byte{}) {
		t.Error("impossible")
	}
}

func TestCPU001(t *testing.T) { work(t) }
func TestCPU002(t *testing.T) { work(t) }
func TestCPU003(t *testing.T) { work(t) }
func TestCPU004(t *testing.T) { work(t) }
func TestCPU005(t *testing.T) { work(t) }
func TestCPU006(t *testing.T) { work(t) }
func TestCPU007(t *testing.T) { work(t) }
func TestCPU008(t *testing.T) { work(t) }
func TestCPU009(t *testing.T) { work(t) }
func TestCPU010(t *testing.T) { work(t) }
func TestCPU011(t *testing.T) { work(t) }
func TestCPU012(t *testing.T) { work(t) }
func TestCPU013(t *testing.T) { work(t) }
func TestCPU014(t *testing.T) { work(t) }
func TestCPU015(t *testing.T) { work(t) }
func TestCPU016(t *testing.T) { work(t) }
func TestCPU017(t *testing.T) { work(t) }
func TestCPU018(t *testing.T) { work(t) }
func TestCPU019(t *testing.T) { work(t) }
func TestCPU020(t *testing.T) { work(t) }
func TestCPU021(t *testing.T) { work(t) }
func TestCPU022(t *testing.T) { work(t) }
func TestCPU023(t *testing.T) { work(t) }
func TestCPU024(t *testing.T) { work(t) }
func TestCPU025(t *testing.T) { work(t) }
func TestCPU026(t *testing.T) { work(t) }
func TestCPU027(t *testing.T) { work(t) }
func TestCPU028(t *testing.T) { work(t) }
func TestCPU029(t *testing.T) { work(t) }
func TestCPU030(t *testing.T) { work(t) }
func TestCPU031(t *testing.T) { work(t) }
func TestCPU032(t *testing.T) { work(t) }
func TestCPU033(t *testing.T) { work(t) }
func TestCPU034(t *testing.T) { work(t) }
func TestCPU035(t *testing.T) { work(t) }
func TestCPU036(t *testing.T) { work(t) }
func TestCPU037(t *testing.T) { work(t) }
func TestCPU038(t *testing.T) { work(t) }
func TestCPU039(t *testing.T) { work(t) }
func TestCPU040(t *testing.T) { work(t) }
func TestCPU041(t *testing.T) { work(t) }
func TestCPU042(t *testing.T) { work(t) }
func TestCPU043(t *testing.T) { work(t) }
func TestCPU044(t *testing.T) { work(t) }
func TestCPU045(t *testing.T) { work(t) }
func TestCPU046(t *testing.T) { work(t) }
func TestCPU047(t *testing.T) { work(t) }
func TestCPU048(t *testing.T) { work(t) }
func TestCPU049(t *testing.T) { work(t) }
func TestCPU050(t *testing.T) { work(t) }
func TestCPU051(t *testing.T) { work(t) }
func TestCPU052(t *testing.T) { work(t) }
func TestCPU053(t *testing.T) { work(t) }
func TestCPU054(t *testing.T) { work(t) }
func TestCPU055(t *testing.T) { work(t) }
func TestCPU056(t *testing.T) { work(t) }
func TestCPU057(t *testing.T) { work(t) }
func TestCPU058(t *testing.T) { work(t) }
func TestCPU059(t *testing.T) { work(t) }
func TestCPU060(t *testing.T) { work(t) }
func TestCPU061(t *testing.T) { work(t) }
func TestCPU062(t *testing.T) { work(t) }
func TestCPU063(t *testing.T) { work(t) }
func TestCPU064(t *testing.T) { work(t) }
func TestCPU065(t *testing.T) { work(t) }
func TestCPU066(t *testing.T) { work(t) }
func TestCPU067(t *testing.T) { work(t) }
func TestCPU068(t *testing.T) { work(t) }
func TestCPU069(t *testing.T) { work(t) }
func TestCPU070(t *testing.T) { work(t) }
func TestCPU071(t *testing.T) { work(t) }
func TestCPU072(t *testing.T) { work(t) }
func TestCPU073(t *testing.T) { work(t) }
func TestCPU074(t *testing.T) { work(t) }
func TestCPU075(t *testing.T) { work(t) }
func TestCPU076(t *testing.T) { work(t) }
func TestCPU077(t *testing.T) { work(t) }
func TestCPU078(t *testing.T) { work(t) }
func TestCPU079(t *testing.T) { work(t) }
func TestCPU080(t *testing.T) { work(t) }
func TestCPU081(t *testing.T) { work(t) }
func TestCPU082(t *testing.T) { work(t) }
func TestCPU083(t *testing.T) { work(t) }
func TestCPU084(t *testing.T) { work(t) }
func TestCPU085(t *testing.T) { work(t) }
func TestCPU086(t *testing.T) { work(t) }
func TestCPU087(t *testing.T) { work(t) }
func TestCPU088(t *testing.T) { work(t) }
func TestCPU089(t *testing.T) { work(t) }
func TestCPU090(t *testing.T) { work(t) }
func TestCPU091(t *testing.T) { work(t) }
func TestCPU092(t *testing.T) { work(t) }
func TestCPU093(t *testing.T) { work(t) }
func TestCPU094(t *testing.T) { work(t) }
func TestCPU095(t *testing.T) { work(t) }
func TestCPU096(t *testing.T) { work(t) }
func TestCPU097(t *testing.T) { work(t) }
func TestCPU098(t *testing.T) { work(t) }
func TestCPU099(t *testing.T) { work(t) }
func TestCPU100(t *testing.T) { work(t) }
func TestCPU101(t *testing.T) { work(t) }
func TestCPU102(t *testing.T) { work(t) }
func TestCPU103(t *testing.T) { work(t) }
func TestCPU104(t *testing.T) { work(t) }
func TestCPU105(t *testing.T) { work(t) }
func TestCPU106(t *testing.T) { work(t) }
func TestCPU107(t *testing.T) { work(t) }
func TestCPU108(t *testing.T) { work(t) }
func TestCPU109(t *testing.T) { work(t) }
func TestCPU110(t *testing.T) { work(t) }
func TestCPU111(t *testing.T) { work(t) }
func TestCPU112(t *testing.T) { work(t) }
func TestCPU113(t *testing.T) { work(t) }
func TestCPU114(t *testing.T) { work(t) }
func TestCPU115(t *testing.T) { work(t) }
func TestCPU116(t *testing.T) { work(t) }
func TestCPU117(t *testing.T) { work(t) }
func TestCPU118(t *testing.T) { work(t) }
func TestCPU119(t *testing.T) { work(t) }
func TestCPU120(t *testing.T) { work(t) }
func TestCPU121(t *testing.T) { work(t) }
func TestCPU122(t *testing.T) { work(t) }
func TestCPU123(t *testing.T) { work(t) }
func TestCPU124(t *testing.T) { work(t) }
func TestCPU125(t *testing.T) { work(t) }
func TestCPU126(t *testing.T) { work(t) }
func TestCPU127(t *testing.T) { work(t) }
func TestCPU128(t *testing.T) { work(t) }
func TestCPU129(t *testing.T) { work(t) }
func TestCPU130(t *testing.T) { work(t) }
func TestCPU131(t *testing.T) { work(t) }
func TestCPU132(t *testing.T) { work(t) }
func TestCPU133(t *testing.T) { work(t) }
func TestCPU134(t *testing.T) { work(t) }
func TestCPU135(t *testing.T) { work(t) }
func TestCPU136(t *testing.T) { work(t) }
func TestCPU137(t *testing.T) { work(t) }
func TestCPU138(t *testing.T) { work(t) }
func TestCPU139(t *testing.T) { work(t) }
func TestCPU140(t *testing.T) { work(t) }
func TestCPU141(t *testing.T) { work(t) }
func TestCPU142(t *testing.T) { work(t) }
func TestCPU143(t *testing.T) { work(t) }
func TestCPU144(t *testing.T) { work(t) }
func TestCPU145(t *testing.T) { work(t) }
func TestCPU146(t *testing.T) { work(t) }
func TestCPU147(t *testing.T) { work(t) }
func TestCPU148(t *testing.T) { work(t) }
func TestCPU149(t *testing.T) { work(t) }
func TestCPU150(t *testing.T) { work(t) }
func TestCPU151(t *testing.T) { work(t) }
func TestCPU152(t *testing.T) { work(t) }
func TestCPU153(t *testing.T) { work(t) }
func TestCPU154(t *testing.T) { work(t) }
func TestCPU155(t *testing.T) { work(t) }
func TestCPU156(t *testing.T) { work(t) }
func TestCPU157(t *testing.T) { work(t) }
func TestCPU158(t *testing.T) { work(t) }
func TestCPU159(t *testing.T) { work(t) }
func TestCPU160(t *testing.T) { work(t) }
