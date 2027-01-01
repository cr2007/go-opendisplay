//go:build !purego

#include "textflag.h"

// The bytes of 4 RGBA pixels by channel: r0 r2 r1 r3 g0 g2 g1 g3 b0 b2 b1 b3 and alpha.
DATA mix<>+0(SB)/8, $0x0d0509010c040800
DATA mix<>+8(SB)/8, $0x0f070b030e060a02
GLOBL mix<>(SB), RODATA|NOPTR, $16

DATA evenBytes<>+0(SB)/4, $0x00ff00ff
GLOBL evenBytes<>(SB), RODATA|NOPTR, $4

DATA ones<>+0(SB)/4, $0x00010001
GLOBL ones<>(SB), RODATA|NOPTR, $4

DATA round<>+0(SB)/4, $0x00200000
GLOBL round<>(SB), RODATA|NOPTR, $4

DATA alpha<>+0(SB)/4, $0xff000000
GLOBL alpha<>(SB), RODATA|NOPTR, $4

// Add 4 taps of one output pixel of two rows: low digits to L, high digits to H.
#define TAPS(src, o, L, H) \
	VMOVDQU      (src), X0       \
	VINSERTI128  $1, (src)(R9*1), Y0, Y0 \
	ADDQ         $16, src        \
	VPSHUFB      Y14, Y0, Y0     \
	VPBROADCASTD (o+8)(R11), Y1  \
	VPMADDUBSW   Y1, Y0, Y1      \
	VPADDW       Y1, H, H        \
	VPAND        Y15, Y0, Y1     \
	VPSRLW       $8, Y0, Y0      \
	VPBROADCASTD (o+0)(R11), Y2  \
	VPMADDWD     Y2, Y1, Y1      \
	VPBROADCASTD (o+4)(R11), Y2  \
	VPMADDWD     Y2, Y0, Y0      \
	VPADDD       Y1, L, L        \
	VPADDD       Y0, L, L

// Join the digits of one output pixel and shift.
#define JOIN(L, H) \
	VPMADDWD Y11, H, H  \
	VPSLLD   $16, H, H  \
	VPADDD   H, L, L    \
	VPSRAD   $22, L, L

// func hRowsAVX2(p, q, a, b *byte, start *int32, k *uint32, groups, quads int)
TEXT ·hRowsAVX2(SB), NOSPLIT, $0-64
	MOVQ p+0(FP), DI
	MOVQ q+8(FP), SI
	MOVQ a+16(FP), R8
	MOVQ b+24(FP), R9
	MOVQ start+32(FP), R10
	MOVQ k+40(FP), R11
	MOVQ groups+48(FP), R12
	MOVQ quads+56(FP), CX
	SUBQ R8, R9
	VPBROADCASTD   evenBytes<>(SB), Y15
	VBROADCASTI128 mix<>(SB), Y14
	VPBROADCASTD   round<>(SB), Y13
	VPBROADCASTD   alpha<>(SB), Y12
	VPBROADCASTD   ones<>(SB), Y11

quad:
	MOVLQSX 0(R10), AX
	MOVLQSX 4(R10), BX
	MOVLQSX 8(R10), DX
	MOVLQSX 12(R10), R13
	ADDQ    R8, AX
	ADDQ    R8, BX
	ADDQ    R8, DX
	ADDQ    R8, R13
	VMOVDQA Y13, Y3
	VMOVDQA Y13, Y4
	VMOVDQA Y13, Y5
	VMOVDQA Y13, Y6
	VPXOR   Y7, Y7, Y7
	VPXOR   Y8, Y8, Y8
	VPXOR   Y9, Y9, Y9
	VPXOR   Y10, Y10, Y10
	MOVQ    R12, R14

group:
	TAPS(AX, 0, Y3, Y7)
	TAPS(BX, 12, Y4, Y8)
	TAPS(DX, 24, Y5, Y9)
	TAPS(R13, 36, Y6, Y10)
	ADDQ $48, R11
	DECQ R14
	JNZ  group

	// Join, clamp and store 4 pixels of each row.
	JOIN(Y3, Y7)
	JOIN(Y4, Y8)
	JOIN(Y5, Y9)
	JOIN(Y6, Y10)
	VPACKSSDW    Y4, Y3, Y3
	VPACKSSDW    Y6, Y5, Y5
	VPACKUSWB    Y5, Y3, Y3
	VPOR         Y12, Y3, Y3
	VMOVDQU      X3, (DI)
	VEXTRACTI128 $1, Y3, (SI)
	ADDQ         $16, R10
	ADDQ         $16, DI
	ADDQ         $16, SI
	DECQ         CX
	JNZ          quad
	VZEROUPPER
	RET

// Add the product of the words of T with the low digits to the sums L.
#define LOW(unpack, T, L) \
	unpack   Y15, T, Y4 \
	VPMADDWD Y6, Y4, Y4 \
	VPADDD   Y4, L, L

// func vRowAVX2(dst *byte, rows **byte, k *uint32, x, pairs, blocks int)
TEXT ·vRowAVX2(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ rows+8(FP), SI
	MOVQ k+16(FP), R11
	MOVQ x+24(FP), BX
	MOVQ pairs+32(FP), R12
	MOVQ blocks+40(FP), CX
	VPXOR        Y15, Y15, Y15
	VPBROADCASTD round<>(SB), Y14
	VPBROADCASTD alpha<>(SB), Y7

block:
	VMOVDQA Y14, Y8
	VMOVDQA Y14, Y9
	VMOVDQA Y14, Y10
	VMOVDQA Y14, Y11
	VPXOR   Y12, Y12, Y12
	VPXOR   Y13, Y13, Y13
	MOVQ    SI, R8
	MOVQ    R11, R9
	MOVQ    R12, AX

pair:
	// Mix the bytes of two rows.
	MOVQ       (R8), DX
	MOVQ       8(R8), R10
	VMOVDQU    (DX)(BX*1), Y0
	VMOVDQU    (R10)(BX*1), Y1
	VPUNPCKLBW Y1, Y0, Y2
	VPUNPCKHBW Y1, Y0, Y3
	// Add the products with the high and the low digits.
	VPBROADCASTD 4(R9), Y5
	VPBROADCASTD (R9), Y6
	VPMADDUBSW   Y5, Y2, Y4
	VPADDW       Y4, Y12, Y12
	VPMADDUBSW   Y5, Y3, Y4
	VPADDW       Y4, Y13, Y13
	LOW(VPUNPCKLBW, Y2, Y8)
	LOW(VPUNPCKHBW, Y2, Y9)
	LOW(VPUNPCKLBW, Y3, Y10)
	LOW(VPUNPCKHBW, Y3, Y11)
	ADDQ $16, R8
	ADDQ $8, R9
	DECQ AX
	JNZ  pair

	// Join the digits, shift, clamp and store 8 pixels.
	VPSRAD    $16, Y8, Y8
	VPSRAD    $16, Y9, Y9
	VPSRAD    $16, Y10, Y10
	VPSRAD    $16, Y11, Y11
	VPACKSSDW Y9, Y8, Y8
	VPACKSSDW Y11, Y10, Y10
	VPADDW    Y12, Y8, Y8
	VPADDW    Y13, Y10, Y10
	VPSRAW    $6, Y8, Y8
	VPSRAW    $6, Y10, Y10
	VPACKUSWB Y10, Y8, Y8
	VPOR      Y7, Y8, Y8
	VMOVDQU   Y8, (DI)(BX*1)
	ADDQ      $32, BX
	DECQ      CX
	JNZ       block
	VZEROUPPER
	RET
