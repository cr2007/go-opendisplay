//go:build !purego

#include "textflag.h"

// func paethRows(dst, dst2, up, row, row2 *byte, pixels, channels int, alpha uint32)
TEXT ·paethRows(SB), NOSPLIT, $0-60
	MOVQ    dst+0(FP), DI
	MOVQ    dst2+8(FP), R8
	MOVQ    up+16(FP), SI
	MOVQ    row+24(FP), DX
	MOVQ    row2+32(FP), R9
	MOVQ    pixels+40(FP), CX
	MOVQ    channels+48(FP), BX
	MOVL    alpha+56(FP), X7
	PSHUFL  $0, X7, X7
	PXOR    X6, X6

	// left (X0) and above left (X1): pixel 0 of row 1, zeros for row 2
	MOVL      (DI), X0
	PUNPCKLBW X6, X0
	MOVL      (SI), X1
	PUNPCKLBW X6, X1

loop:
	ADDQ $4, DI
	ADDQ $4, SI
	ADDQ BX, DX

	// above (X2): the row before, and row 1 one pixel back
	MOVL       (SI), X2
	PUNPCKLBW  X6, X2
	PUNPCKLQDQ X0, X2

	// 3 * above left - left - above (X3)
	MOVO  X1, X3
	PADDW X1, X3
	PADDW X1, X3
	PSUBW X0, X3
	PSUBW X2, X3

	// min (X4) and max (X0) of left and above
	MOVO   X0, X4
	PMINSW X2, X4
	PMAXSW X2, X0

	// max > X3 (X5), X3 > min (X3)
	MOVO    X0, X5
	PCMPGTW X3, X5
	PCMPGTW X4, X3

	// the prediction (X1)
	PAND  X3, X1
	PAND  X5, X1
	PANDN X4, X5
	PANDN X0, X3
	POR   X3, X5
	POR   X5, X1

	// the pixels of both rows (X0)
	MOVL       (DX), X0
	MOVL       (R9), X4
	PUNPCKLLQ  X4, X0
	PUNPCKLBW  X6, X0
	PADDB      X1, X0
	MOVO       X2, X1

	// write them with their alpha
	MOVO     X0, X5
	PACKUSWB X5, X5
	POR      X7, X5
	MOVL     X5, (DI)
	PSRLQ    $32, X5
	MOVL     X5, (R8)
	ADDQ     $4, R8
	ADDQ     BX, R9
	DECQ     CX
	JNZ      loop
	RET

// STORE writes the pixel in from with its alpha, and goes to the next one.
#define STORE(from) \
	POR X7, from    \
	MOVL from, (DI) \
	ADDQ BX, DX     \
	ADDQ $4, DI     \
	DECQ CX

// func rowSSE2(dst, up, row *byte, pixels, filter, channels int, alpha uint32)
TEXT ·rowSSE2(SB), NOSPLIT, $0-52
	MOVQ dst+0(FP), DI
	MOVQ up+8(FP), SI
	MOVQ row+16(FP), DX
	MOVQ pixels+24(FP), CX
	MOVQ filter+32(FP), AX
	MOVQ channels+40(FP), BX
	MOVL alpha+48(FP), X7
	PXOR X0, X0
	CMPQ AX, $2
	JB   sub
	JEQ  up
	PCMPEQB X6, X6
	MOVO    X6, X0

	// X0 is NOT left. NOT p is the PAVGB of NOT left and NOT above, and the next
	// X0 is NOT p - x
average:
	MOVL  (SI), X1
	PXOR  X6, X1
	PAVGB X1, X0
	MOVL  (DX), X2
	PSUBB X2, X0
	MOVO  X0, X3
	PXOR  X6, X3
	ADDQ  $4, SI
	STORE(X3)
	JNZ   average
	RET

sub:
	MOVL  (DX), X1
	PADDB X1, X0
	MOVO  X0, X3
	STORE(X3)
	JNZ   sub
	RET

up:
	MOVL  (DX), X0
	MOVL  (SI), X1
	PADDB X1, X0
	ADDQ  $4, SI
	STORE(X0)
	JNZ   up
	RET

// PIXELS reads 4 bytes at p, p+s, p+2*s and p+t, and makes each byte a word.
#define PIXELS(p, s, t, lo, hi, to) \
	VMOVD (p), lo                    \
	VPINSRD $1, (p)(s*1), lo, lo     \
	VMOVD (p)(s*2), hi               \
	VPINSRD $1, (p)(t*1), hi, hi     \
	VPUNPCKLQDQ hi, lo, lo           \
	VPMOVZXBW lo, to

// func paethAVX2(dst, up, row *byte, stride, size, pixels, channels int, alpha uint32)
TEXT ·paethAVX2(SB), NOSPLIT, $0-60
	MOVQ dst+0(FP), DI
	MOVQ up+8(FP), SI
	MOVQ row+16(FP), DX
	MOVQ stride+24(FP), R8
	MOVQ size+32(FP), R9
	MOVQ pixels+40(FP), CX
	MOVQ channels+48(FP), BX
	MOVL alpha+56(FP), AX
	VMOVD AX, X15
	VPBROADCASTD X15, Y15
	LEAQ (R8)(R8*2), R10
	LEAQ (R9)(R9*2), R11

	// left (Y0) and above left (Y1)
	PIXELS(DI, R8, R10, X0, X6, Y0)
	PIXELS(SI, R8, R10, X1, X6, Y1)

four:
	ADDQ $4, DI
	ADDQ $4, SI
	ADDQ BX, DX
	PIXELS(SI, R8, R10, X2, X6, Y2)
	PIXELS(DX, R9, R11, X7, X6, Y7)

	// 3 * above left - above - left (Y3), min (Y4) and max (Y5) of left and above
	VPADDW  Y1, Y1, Y3
	VPADDW  Y1, Y3, Y3
	VPSUBW  Y2, Y3, Y3
	VPSUBW  Y0, Y3, Y3
	VPMINSW Y0, Y2, Y4
	VPMAXSW Y0, Y2, Y5

	// max > Y3 (Y6), Y3 > min (Y3)
	VPCMPGTW Y3, Y5, Y6
	VPCMPGTW Y4, Y3, Y3

	// the prediction and the pixels (Y0)
	VPANDN  Y4, Y6, Y4
	VPANDN  Y5, Y3, Y5
	VPAND   Y3, Y6, Y3
	VPAND   Y1, Y3, Y3
	VPOR    Y4, Y5, Y4
	VPOR    Y3, Y4, Y3
	VPADDB  Y7, Y3, Y0
	VMOVDQA Y2, Y1

	// write them with their alpha
	VPACKUSWB    Y0, Y0, Y5
	VPOR         Y15, Y5, Y5
	VMOVD        X5, (DI)
	VPEXTRD      $1, X5, (DI)(R8*1)
	VEXTRACTI128 $1, Y5, X5
	VMOVD        X5, (DI)(R8*2)
	VPEXTRD      $1, X5, (DI)(R10*1)
	DECQ         CX
	JNZ          four
	VZEROUPPER
	RET
