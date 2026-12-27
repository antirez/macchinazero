package nsfw

// More than 4x2 sums do not fit the 16 floating point registers of amd64.
const blockWidth = 2

func multiplyBlock(acc *[panelWidth * blockWidth]float32, x, w []float32) {
	s00, s01 := acc[0], acc[1]
	s10, s11 := acc[2], acc[3]
	s20, s21 := acc[4], acc[5]
	s30, s31 := acc[6], acc[7]
	for len(x) >= 2 && len(w) >= 4 {
		x0, x1 := x[0], x[1]
		w0, w1, w2, w3 := w[0], w[1], w[2], w[3]
		s00 += x0 * w0
		s01 += x1 * w0
		s10 += x0 * w1
		s11 += x1 * w1
		s20 += x0 * w2
		s21 += x1 * w2
		s30 += x0 * w3
		s31 += x1 * w3
		x, w = x[2:], w[4:]
	}
	acc[0], acc[1] = s00, s01
	acc[2], acc[3] = s10, s11
	acc[4], acc[5] = s20, s21
	acc[6], acc[7] = s30, s31
}
