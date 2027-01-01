//go:build !purego

#include "textflag.h"

// The numbers c, s-c and c+s of each rotation, then the scales.
DATA k<>+0(SB)/4, $0x00011518
DATA k<>+4(SB)/4, $0xfffc4df2
DATA k<>+8(SB)/4, $0xfffe7822
DATA k<>+12(SB)/4, $0x00000454
DATA k<>+16(SB)/4, $0xfffff138
DATA k<>+20(SB)/4, $0xfffff9e0
DATA k<>+24(SB)/4, $0x00000d4e
DATA k<>+28(SB)/4, $0xffffe9ce
DATA k<>+32(SB)/4, $0x0000046a
DATA k<>+36(SB)/4, $0x00000fb1
DATA k<>+40(SB)/4, $0xffffed30
DATA k<>+44(SB)/4, $0x00000c92
DATA k<>+48(SB)/4, $0x000000b5
DATA k<>+52(SB)/4, $0x00002d41
DATA k<>+56(SB)/4, $0x00080000
DATA k<>+60(SB)/4, $0x80808080
GLOBL k<>(SB), RODATA|NOPTR, $64

// The quarters of 4 rows, from the order of two packs to the order of the rows.
DATA order<>+0(SB)/8, $0x0000000400000000
DATA order<>+8(SB)/8, $0x0000000500000001
DATA order<>+16(SB)/8, $0x0000000600000002
DATA order<>+24(SB)/8, $0x0000000700000003
GLOBL order<>(SB), RODATA|NOPTR, $32

// a, b = a+b, a-b
#define BUTTERFLY(a, b, t) \
	VPSUBD  b, a, t \
	VPADDD  b, a, a \
	VMOVDQA t, b

// a, b = a*c + b*s, b*c - a*s with the numbers at o.
#define ROTATE(a, b, o, t, u) \
	VPADDD       b, a, t           \
	VPBROADCASTD k<>+(o+0)(SB), u  \
	VPMULLD      u, t, t           \
	VPBROADCASTD k<>+(o+4)(SB), u  \
	VPMULLD      u, b, b           \
	VPBROADCASTD k<>+(o+8)(SB), u  \
	VPMULLD      u, a, u           \
	VPADDD       b, t, a           \
	VPSUBD       u, t, b

// Transform the odd half, x4 to x7, and join it with the even half.
#define ODD(x0, x1, x2, x3, x4, x5, x6, x7, shift, t, u) \
	BUTTERFLY(x7, x4, t)     \
	BUTTERFLY(x7, x5, t)     \
	BUTTERFLY(x4, x6, t)     \
	VPSRAD $shift, x4, x4    \
	VPSRAD $shift, x5, x5    \
	VPSRAD $shift, x6, x6    \
	VPSRAD $shift, x7, x7    \
	ROTATE(x4, x7, 24, t, u) \
	ROTATE(x5, x6, 36, t, u) \
	BUTTERFLY(x0, x7, t)     \
	BUTTERFLY(x1, x6, t)     \
	BUTTERFLY(x2, x5, t)     \
	BUTTERFLY(x3, x4, t)

// Shift, clamp and order 4 rows.
#define PACK(a, b, c, d) \
	VPSRAD    $18, a, a \
	VPSRAD    $18, b, b \
	VPSRAD    $18, c, c \
	VPSRAD    $18, d, d \
	VPACKSSDW b, a, a   \
	VPACKSSDW d, c, c   \
	VPACKSSWB c, a, a   \
	VPXOR     Y1, a, a  \
	VPERMD    a, Y0, a

// func idctAVX2(dst *byte, stride int, b *[64]int32)
TEXT ·idctAVX2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ stride+8(FP), DX
	MOVQ b+16(FP), SI

	// Transform the 8 rows: one register for each column.
	VPBROADCASTD k<>+48(SB), Y8
	VMOVDQU      0(SI), Y0
	VMOVDQU      32(SI), Y7
	VMOVDQU      64(SI), Y2
	VMOVDQU      128(SI), Y1
	VMOVDQU      192(SI), Y3
	VMOVDQU      224(SI), Y4
	VPSLLD       $17, Y0, Y0
	VPSLLD       $7, Y7, Y7
	VPMULLD      96(SI), Y8, Y5
	VPSLLD       $17, Y1, Y1
	VPMULLD      160(SI), Y8, Y6
	VPSLLD       $7, Y4, Y4
	BUTTERFLY(Y0, Y1, Y8)
	ROTATE(Y2, Y3, 0, Y8, Y9)
	BUTTERFLY(Y1, Y2, Y8)
	BUTTERFLY(Y0, Y3, Y8)
	ODD(Y0, Y1, Y2, Y3, Y4, Y5, Y6, Y7, 2, Y8, Y9)

	// Clear the block.
	VPXOR   Y8, Y8, Y8
	VMOVDQU Y8, 0(SI)
	VMOVDQU Y8, 32(SI)
	VMOVDQU Y8, 64(SI)
	VMOVDQU Y8, 96(SI)
	VMOVDQU Y8, 128(SI)
	VMOVDQU Y8, 160(SI)
	VMOVDQU Y8, 192(SI)
	VMOVDQU Y8, 224(SI)

	// Turn the columns into rows.
	VPUNPCKLDQ  Y1, Y0, Y8
	VPUNPCKHDQ  Y1, Y0, Y9
	VPUNPCKLDQ  Y3, Y2, Y10
	VPUNPCKHDQ  Y3, Y2, Y11
	VPUNPCKLDQ  Y5, Y4, Y12
	VPUNPCKHDQ  Y5, Y4, Y13
	VPUNPCKLDQ  Y7, Y6, Y14
	VPUNPCKHDQ  Y7, Y6, Y15
	VPUNPCKLQDQ Y10, Y8, Y0
	VPUNPCKHQDQ Y10, Y8, Y1
	VPUNPCKLQDQ Y11, Y9, Y2
	VPUNPCKHQDQ Y11, Y9, Y3
	VPUNPCKLQDQ Y14, Y12, Y4
	VPUNPCKHQDQ Y14, Y12, Y5
	VPUNPCKLQDQ Y15, Y13, Y6
	VPUNPCKHQDQ Y15, Y13, Y7
	VPERM2I128  $0x20, Y4, Y0, Y8
	VPERM2I128  $0x31, Y4, Y0, Y9
	VPERM2I128  $0x20, Y6, Y2, Y10
	VPERM2I128  $0x31, Y6, Y2, Y11
	VPERM2I128  $0x31, Y7, Y3, Y12
	VPERM2I128  $0x20, Y7, Y3, Y13
	VPERM2I128  $0x31, Y5, Y1, Y14
	VPERM2I128  $0x20, Y5, Y1, Y15

	// Transform the 8 columns.
	VPBROADCASTD k<>+56(SB), Y0
	VPADDD       Y0, Y8, Y8
	BUTTERFLY(Y8, Y9, Y0)
	VPSRAD       $2, Y8, Y8
	VPSRAD       $2, Y9, Y9
	VPSRAD       $13, Y10, Y10
	VPSRAD       $13, Y11, Y11
	ROTATE(Y10, Y11, 12, Y0, Y1)
	BUTTERFLY(Y9, Y10, Y0)
	BUTTERFLY(Y8, Y11, Y0)
	VPBROADCASTD k<>+52(SB), Y0
	VPSRAD       $13, Y13, Y13
	VPSRAD       $13, Y14, Y14
	VPMULLD      Y0, Y13, Y13
	VPMULLD      Y0, Y14, Y14
	ODD(Y8, Y9, Y10, Y11, Y12, Y13, Y14, Y15, 14, Y0, Y1)

	// Store the 8 rows.
	VMOVDQU      order<>(SB), Y0
	VPBROADCASTD k<>+60(SB), Y1
	PACK(Y8, Y9, Y10, Y11)
	PACK(Y12, Y13, Y14, Y15)
	LEAQ         (DX)(DX*2), R8
	LEAQ         (DI)(DX*4), R9
	VEXTRACTI128 $1, Y8, X9
	VEXTRACTI128 $1, Y12, X13
	VMOVQ        X8, (DI)
	VMOVHPS      X8, (DI)(DX*1)
	VMOVQ        X9, (DI)(DX*2)
	VMOVHPS      X9, (DI)(R8*1)
	VMOVQ        X12, (R9)
	VMOVHPS      X12, (R9)(DX*1)
	VMOVQ        X13, (R9)(DX*2)
	VMOVHPS      X13, (R9)(R8*1)
	VZEROUPPER
	RET
