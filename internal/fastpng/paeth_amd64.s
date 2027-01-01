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
