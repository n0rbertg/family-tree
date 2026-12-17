package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
)

// Procedurally drawn portraits: a head-and-shoulders figure in sepia, as on
// an old studio photograph. They show nobody.
//
// Everything is integer arithmetic. Floating point may be fused differently
// on another CPU architecture, and one changed pixel would change the file
// and with it the file's name (the SHA-256 of its bytes).

const (
	portraitW = 320
	portraitH = 400
)

type look struct {
	female          bool
	studio          bool  // before about 1950: oval vignette on card, strong sepia
	skin, hair      int64 // luminance, 0 to 255
	cloth, back     int64
	longHair, bun   bool
	moustache, bald bool
	tie             bool
	rx, ry          int64 // head radii in pixels
	dx              int64 // head offset from the centre
	grain           int64
	seed            uint64
}

func lookFor(r *rng, p *person) look {
	l := look{female: p.sex == 'F', studio: p.by < 1950, seed: r.next()}
	l.skin = int64(r.between(170, 200))
	l.hair = int64(r.between(28, 85))
	if p.by < 1925 && r.chance(600) {
		l.hair = int64(r.between(130, 205)) // photographed late in life
	}
	if l.female {
		l.cloth = int64(r.between(70, 150))
		l.longHair = p.by >= 1940 && r.chance(750)
		l.bun = !l.longHair
	} else {
		l.cloth = int64(r.between(32, 70))
		l.moustache = p.by < 1945 && r.chance(650)
		l.bald = p.by < 1945 && r.chance(350)
		l.tie = r.chance(650)
	}
	l.back = int64(r.between(118, 158))
	l.grain = 6
	if !l.studio {
		l.back = int64(r.between(150, 195))
		l.grain = 3
	}
	l.rx = int64(r.between(57, 65))
	l.ry = int64(r.between(74, 83))
	l.dx = int64(r.between(-8, 8))
	return l
}

// ell is the position of (x, y) relative to an ellipse, times 1024: below
// 1024 inside, 1024 on the outline, above outside.
func ell(x, y, cx, cy, rx, ry int64) int64 {
	dx, dy := x-cx, y-cy
	return (dx*dx*ry*ry + dy*dy*rx*rx) * 1024 / (rx * rx * ry * ry)
}

// cover turns ell's result into an opacity from 0 to 256 with a soft edge.
func cover(q, edge int64) int64 {
	switch {
	case q <= 1024-edge:
		return 256
	case q >= 1024+edge:
		return 0
	}
	return (1024 + edge - q) * 256 / (2 * edge)
}

func mix(a, b, alpha int64) int64 { return (a*(256-alpha) + b*alpha) / 256 }

func clamp(v, lo, hi int64) int64 { return min(max(v, lo), hi) }

func pixelNoise(x, y int64, seed uint64) uint64 {
	z := seed ^ (uint64(x) * 0x9e3779b97f4a7c15) ^ (uint64(y) * 0xc2b2ae3d27d4eb4f)
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func renderPortrait(l look) []byte {
	const w, h = int64(portraitW), int64(portraitH)
	img := image.NewRGBA(image.Rect(0, 0, portraitW, portraitH))
	cx := w/2 + l.dx
	hy := h * 40 / 100 // centre of the head
	rx, ry := l.rx, l.ry
	neckBase := hy + ry*118/100

	for y := int64(0); y < h; y++ {
		for x := int64(0); x < w; x++ {
			dx := x - cx

			// backdrop, lighter behind the head
			q := min(ell(x, y, w/2, h*45/100, w*80/100, h*80/100), 1024)
			lum := l.back + 28 - 64*q/1024

			// long hair falls behind the shoulders
			if l.longHair {
				qh := ell(x, y, cx, hy+ry*22/100, rx*128/100, ry*140/100)
				lum = mix(lum, l.hair+10, cover(qh, 60))
			}

			// shoulders
			qt := ell(x, y, cx, h*104/100, w*47/100, h*42/100)
			lum = mix(lum, l.cloth-18*min(qt, 1024)/1024+dx*8/(w/2), cover(qt, 24))

			// shirt front and tie, or a light collar
			if y > neckBase-6 {
				if !l.female {
					half := (y - neckBase + 6) * 55 / 100
					a := clamp((half-abs64(dx))*64, 0, 256)
					lum = mix(lum, 226, a*cover(qt, 24)/256)
					if l.tie {
						ta := clamp((5+(y-neckBase)/12-abs64(dx))*96, 0, 256)
						lum = mix(lum, 52, min(ta, a))
					}
				} else {
					qc := ell(x, y, cx, neckBase+4, rx*98/100, 30)
					ring := cover(qc, 90) - cover(qc*2, 90)
					lum = mix(lum, 214, clamp(ring, 0, 256)*cover(qt, 24)/256)
				}
			}

			// neck
			qn := ell(x, y, cx, hy+ry*96/100, rx*46/100, ry*52/100)
			lum = mix(lum, l.skin-30, cover(qn, 70))

			// a bun on top of the head
			if l.bun {
				qb := ell(x, y, cx, hy-ry*112/100, rx*44/100, ry*26/100)
				lum = mix(lum, l.hair, cover(qb, 90))
			}

			// ears, then the head, lit from the right
			for _, side := range [2]int64{-1, 1} {
				qe := ell(x, y, cx+side*rx*98/100, hy+ry*6/100, rx*13/100, ry*17/100)
				lum = mix(lum, l.skin-22, cover(qe, 160))
			}
			qf := ell(x, y, cx, hy, rx, ry)
			face := l.skin - 26*min(qf, 1024)/1024 + dx*10/rx
			lum = mix(lum, face, cover(qf, 36))

			// hair: a cap a little larger than the head, with a window cut out
			// for the face (a high window leaves hair only at the sides)
			qh := ell(x, y, cx, hy-ry*8/100, rx*108/100, ry*104/100)
			window := ell(x, y, cx, hy+ry*40/100, rx*86/100, ry*100/100)
			if l.female {
				window = ell(x, y, cx, hy+ry*44/100, rx*82/100, ry*100/100)
			}
			if l.bald {
				window = ell(x, y, cx, hy+ry*12/100, rx*84/100, ry*124/100)
			}
			ha := cover(qh, 44) * (256 - cover(window, 70)) / 256
			if !l.longHair {
				ha = ha * clamp((hy+ry*4/100-y)*12, 0, 256) / 256 // ends above the ears
			}
			lum = mix(lum, l.hair+dx*6/rx, ha)

			// eyes, brows, nose shadow, mouth
			for _, side := range [2]int64{-1, 1} {
				ex := cx + side*rx*40/100
				lum = mix(lum, 44, cover(ell(x, y, ex, hy-ry*6/100, rx*13/100, ry*6/100), 320)*200/256)
				lum = mix(lum, min(l.hair, 90), cover(ell(x, y, ex, hy-ry*20/100, rx*19/100, ry*4/100), 380)*170/256)
			}
			lum = mix(lum, l.skin-52, cover(ell(x, y, cx+rx*7/100, hy+ry*16/100, rx*7/100, ry*20/100), 500)*110/256)
			lum = mix(lum, l.skin-84, cover(ell(x, y, cx, hy+ry*50/100, rx*27/100, ry*4/100), 420)*190/256)
			if l.moustache {
				lum = mix(lum, min(l.hair, 110), cover(ell(x, y, cx, hy+ry*38/100, rx*36/100, ry*8/100), 300)*230/256)
			}

			// card and oval vignette, or darker corners
			qv := ell(x, y, w/2, h/2, w*47/100, h*47/100)
			if l.studio {
				lum = mix(lum, 230, 256-cover(qv, 110))
			} else {
				lum -= 34 * clamp(qv-700, 0, 1400) / 1400
			}

			// film grain
			lum += int64(pixelNoise(x, y, l.seed)%uint64(2*l.grain+1)) - l.grain
			lum = clamp(lum, 0, 255)

			var r, g, b int64
			if l.studio {
				r, g, b = 14+lum*1030/1000, 8+lum*900/1000, lum*705/1000
			} else {
				r, g, b = 6+lum*1010/1000, 3+lum*955/1000, lum*850/1000
			}
			img.SetRGBA(int(x), int(y), color.RGBA{
				R: uint8(clamp(r, 0, 255)), G: uint8(clamp(g, 0, 255)), B: uint8(clamp(b, 0, 255)), A: 255})
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
