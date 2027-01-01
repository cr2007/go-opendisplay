//go:build !purego

#include "textflag.h"

// func packBMI2(dst, src *byte, order, codes *[16]byte, mask uint64, bpp, blocks int) uint64
TEXT ·packBMI2(SB), NOSPLIT, $0-64
	MOVQ    dst+0(FP), DI
	MOVQ    src+8(FP), SI
	MOVQ    order+16(FP), AX
	MOVQ    codes+24(FP), BX
	MOVQ    mask+32(FP), R8
	MOVQ    bpp+40(FP), R9
	MOVQ    blocks+48(FP), CX
	VMOVDQU (AX), X5
	VMOVDQU (BX), X6
	VPXOR   X7, X7, X7

loop:
	// Look up the codes of 16 pixels, in the order of the bits.
	VMOVDQU (SI), X0
	VPOR    X0, X7, X7
	VPSHUFB X5, X0, X0
	VPSHUFB X0, X6, X0
	// Put the bits of 8 pixels together, twice.
	VMOVQ   X0, AX
	VPEXTRQ $1, X0, BX
	PEXTQ   R8, AX, AX
	PEXTQ   R8, BX, BX
	MOVQ    AX, (DI)
	MOVQ    BX, (DI)(R9*1)
	LEAQ    (DI)(R9*2), DI
	ADDQ    $16, SI
	DECQ    CX
	JNZ     loop
	VMOVQ   X7, AX
	VPEXTRQ $1, X7, BX
	ORQ     BX, AX
	MOVQ    AX, ret+56(FP)
	RET
