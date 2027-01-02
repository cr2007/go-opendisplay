//go:build !purego

#include "go_asm.h"
#include "textflag.h"

DATA weights<>+0(SB)/8, $0x191a1b1c1d1e1f20
DATA weights<>+8(SB)/8, $0x1112131415161718
DATA weights<>+16(SB)/8, $0x090a0b0c0d0e0f10
DATA weights<>+24(SB)/8, $0x0102030405060708
GLOBL weights<>(SB), RODATA|NOPTR, $32

// func sumsAVX2(p *[1024]byte) (one, two uint64)
TEXT ·sumsAVX2(SB), NOSPLIT, $0-24
	MOVQ     p+0(FP), SI
	MOVQ     $(const_adlerBlock/32), CX
	VPXOR    X0, X0, X0
	VPXOR    X1, X1, X1
	VPXOR    X2, X2, X2
	VPXOR    X3, X3, X3
	VMOVDQU  weights<>(SB), Y4
	VPCMPEQW Y5, Y5, Y5
	VPSRLW   $15, Y5, Y5

	// Y1 the bytes, Y2 the sum of Y1 before each step, Y3 the weights in a step
loop:
	VPADDD     Y1, Y2, Y2
	VMOVDQU    (SI), Y6
	VPSADBW    Y0, Y6, Y7
	VPADDD     Y7, Y1, Y1
	VPMADDUBSW Y4, Y6, Y6
	VPMADDWD   Y5, Y6, Y6
	VPADDD     Y6, Y3, Y3
	ADDQ       $32, SI
	DECQ       CX
	JNZ        loop

	// add the lanes: 32 * Y2 + Y3
	VPSLLD       $5, Y2, Y2
	VPADDD       Y2, Y3, Y3
	VEXTRACTI128 $1, Y3, X6
	VPADDD       X6, X3, X3
	VPSHUFD      $0x4e, X3, X6
	VPADDD       X6, X3, X3
	VPSHUFD      $0xb1, X3, X6
	VPADDD       X6, X3, X3
	VMOVD        X3, AX
	VEXTRACTI128 $1, Y1, X6
	VPADDD       X6, X1, X1
	VPSHUFD      $0x4e, X1, X6
	VPADDD       X6, X1, X1
	VMOVD        X1, BX
	MOVQ         BX, one+8(FP)
	MOVQ         AX, two+16(FP)
	VZEROUPPER
	RET
