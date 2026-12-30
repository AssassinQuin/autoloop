package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
)

// 登录链接只在本机编码，不交给在线二维码服务。固定 QR 版本 6-L，
// 字节模式最多 134 字节，两个数据块各 68 字节和 18 字节纠错码。
func wxQRCode(link string) ([]byte, error) {
	if len(link) == 0 || len(link) > 134 {
		return nil, fmt.Errorf("微信登录链接长度不支持，未生成二维码")
	}
	data := []byte{0x40 | byte(len(link)>>4), byte(len(link) << 4)}
	for _, c := range []byte(link) {
		data[len(data)-1] |= c >> 4
		data = append(data, c<<4)
	}
	for pad := byte(0xec); len(data) < 136; pad ^= 0xfd {
		data = append(data, pad)
	}
	var blocks [2][]byte
	for i := range blocks {
		part := data[i*68 : (i+1)*68]
		blocks[i] = append(append([]byte{}, part...), wxParity(part)...)
	}
	var stream []byte
	for i := 0; i < 86; i++ {
		stream = append(stream, blocks[0][i], blocks[1][i])
	}
	const n = 41
	var grid, fixed [n][n]bool
	set := func(x, y int, dark bool) {
		if x >= 0 && x < n && y >= 0 && y < n {
			grid[y][x] = dark
			fixed[y][x] = true
		}
	}
	for i := 0; i < n; i++ {
		set(6, i, i%2 == 0)
		set(i, 6, i%2 == 0)
	}
	pattern := func(cx, cy, r int) {
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				d := max(dx, -dx, dy, -dy)
				set(cx+dx, cy+dy, d == 0 || r == 4 && (d == 1 || d == 3) || r == 2 && d == 2)
			}
		}
	}
	pattern(3, 3, 4)
	pattern(n-4, 3, 4)
	pattern(3, n-4, 4)
	pattern(34, 34, 2)
	// 低纠错等级，掩模 0 的两份格式信息。
	bit := func(i int) bool { return (0x77c4>>i)&1 != 0 }
	for i := 0; i < 6; i++ {
		set(8, i, bit(i))
	}
	set(8, 7, bit(6))
	set(8, 8, bit(7))
	set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		set(n-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		set(8, n-15+i, bit(i))
	}
	set(8, n-8, true)
	pos := 0
	up := true
	for col := n - 1; col > 0; col -= 2 {
		if col == 6 {
			col--
		}
		for row := 0; row < n; row++ {
			y := row
			if up {
				y = n - 1 - row
			}
			for x := col; x >= col-1; x-- {
				if fixed[y][x] {
					continue
				}
				on := pos/8 < len(stream) && stream[pos/8]&(128>>(pos%8)) != 0
				grid[y][x] = on != ((x+y)%2 == 0)
				pos++
			}
		}
		up = !up
	}
	const size = (n + 8) * 10
	img := image.NewGray(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			i, j := x/10-4, y/10-4
			if i < 0 || j < 0 || i >= n || j >= n || !grid[j][i] {
				img.Pix[y*size+x] = 255
			}
		}
	}
	var out bytes.Buffer
	err := png.Encode(&out, img)
	return out.Bytes(), err
}

// QR 标准 Reed-Solomon 纠错，GF(256) 本原多项式 0x11d。
func wxParity(part []byte) []byte {
	mul := func(a, b byte) byte {
		var p byte
		for b != 0 {
			if b&1 != 0 {
				p ^= a
			}
			hi := a & 128
			a <<= 1
			if hi != 0 {
				a ^= 0x1d
			}
			b >>= 1
		}
		return p
	}
	gen := []byte{1}
	for root := byte(1); len(gen) <= 18; root = mul(root, 2) {
		gen = append(gen, 0)
		for j := len(gen) - 1; j > 0; j-- {
			gen[j] ^= mul(gen[j-1], root)
		}
	}
	rem := make([]byte, 18)
	for _, c := range part {
		lead := rem[0] ^ c
		copy(rem, rem[1:])
		rem[17] = 0
		for j := range rem {
			rem[j] ^= mul(lead, gen[j+1])
		}
	}
	return rem
}
