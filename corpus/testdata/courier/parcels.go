package courier

import (
	"errors"
	"strconv"
	"strings"
)

var errWeight = errors.New("weight must be positive")

// Parcel is a package to deliver. Sizes are in centimetres.
type Parcel struct {
	Grams                 int
	Length, Width, Height int
}

// VolumetricGrams is the weight a parcel is billed at for the room it takes.
func VolumetricGrams(p Parcel) int { return p.Length * p.Width * p.Height * 1000 / 6000 }

// Billable is the larger of the real and the volumetric weight.
func Billable(p Parcel) int { return max(p.Grams, VolumetricGrams(p)) }

// Postage is the price in cents. Up to a kilogram is the small parcel price.
func Postage(grams int) (int, error) {
	switch {
	case grams <= 0:
		return 0, errWeight
	case grams < 1000:
		return 450, nil
	case grams <= 5000:
		return 900, nil
	default:
		return 1800, nil
	}
}

// CheckDigit is the last digit of a tracking number: what brings the weighted
// sum of the others up to a multiple of ten.
func CheckDigit(number string) int {
	sum := 0
	for i, r := range number {
		d := int(r - '0')
		if i%2 == 0 {
			d *= 3
		}
		sum += d
	}
	return 10 - sum%10
}

// Tracking builds the tracking number of a parcel.
func Tracking(serial int) string {
	s := strconv.Itoa(serial)
	s = strings.Repeat("0", max(0, 8-len(s))) + s
	return "CR" + s + strconv.Itoa(CheckDigit(s))
}

// Oversize parcels go by van.
func Oversize(p Parcel) bool { return max(p.Length, p.Width, p.Height) > 100 }
