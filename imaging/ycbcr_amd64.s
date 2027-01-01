//go:build !purego

#include "textflag.h"

#define WORDS(name, v) \
	DATA name<>+0(SB)/8, $v \
	DATA name<>+8(SB)/8, $v \
	DATA name<>+16(SB)/8, $v \
	DATA name<>+24(SB)/8, $v \
	GLOBL name<>(SB), RODATA|NOPTR, $32

// 128, 91881-65536, -22554, 65536-46802 and 116130-131072 as 16-bit words.
WORDS(center, 0x0080008000800080)
WORDS(redCr, 0x66E966E966E966E9)
WORDS(greenCb, 0xA7E6A7E6A7E6A7E6)
WORDS(greenCr, 0x492E492E492E492E)
WORDS(blueCb, 0xC5A2C5A2C5A2C5A2)

// ADDLUMA adds the luma in Y6 (Y) and Y7 (257*Y) to hi:lo, and puts the high words in hi.
#define ADDLUMA(hi, lo) \
	VPADDW   Y7, lo, lo   \
	VPADDW   Y6, hi, hi   \
	VPMAXUW  Y7, lo, Y13  \
	VPCMPEQW lo, Y13, Y13 \
	VPSUBW   Y15, hi, hi  \
	VPADDW   Y13, hi, hi

// PIXELS puts red, green and blue of 16 pixels as words in r, g and b.
// In: Y2 and Y3 hold Cb and Cr, and Y6 holds Y, as words. Y15 holds -1 words.
#define PIXELS(r, g, b) \
	VPSUBW    center<>(SB), Y2, Y2  \
	VPSUBW    center<>(SB), Y3, Y3  \
	VPSLLW    $8, Y6, Y7            \
	VPOR      Y6, Y7, Y7            \
	VPMULHW   redCr<>(SB), Y3, r    \
	VPMULLW   redCr<>(SB), Y3, Y12  \
	VPADDW    Y3, r, r              \
	ADDLUMA(r, Y12)                 \
	VPMULHW   blueCb<>(SB), Y2, b   \
	VPMULLW   blueCb<>(SB), Y2, Y12 \
	VPADDW    Y2, b, b              \
	VPADDW    Y2, b, b              \
	ADDLUMA(b, Y12)                 \
	VPMULHW   greenCb<>(SB), Y2, g  \
	VPMULLW   greenCb<>(SB), Y2, Y2 \
	VPSUBW    Y3, g, g              \
	VPMULHW   greenCr<>(SB), Y3, Y12 \
	VPMULLW   greenCr<>(SB), Y3, Y3 \
	VPADDW    Y12, g, g             \
	VPADDW    Y2, Y3, Y12           \
	VPMAXUW   Y2, Y12, Y13          \
	VPCMPEQW  Y12, Y13, Y13         \
	VPSUBW    Y15, g, g             \
	VPADDW    Y13, g, g             \
	ADDLUMA(g, Y12)

// func ycbcrAVX2(dst, y, cb, cr *byte, blocks, half int)
TEXT ·ycbcrAVX2(SB), NOSPLIT, $0-48
	MOVQ     dst+0(FP), DI
	MOVQ     y+8(FP), SI
	MOVQ     cb+16(FP), R8
	MOVQ     cr+24(FP), R9
	MOVQ     blocks+32(FP), CX
	MOVQ     half+40(FP), DX
	VPCMPEQW Y15, Y15, Y15
	VPXOR    Y14, Y14, Y14

loop:
	// Load the chroma of 32 pixels.
	TESTQ DX, DX
	JZ    full
	VMOVDQU    (R8), X0
	VMOVDQU    (R9), X1
	VPERMQ     $0x10, Y0, Y0
	VPERMQ     $0x10, Y1, Y1
	VPUNPCKLBW Y0, Y0, Y0
	VPUNPCKLBW Y1, Y1, Y1
	ADDQ       $16, R8
	ADDQ       $16, R9
	JMP        convert

full:
	VMOVDQU (R8), Y0
	VMOVDQU (R9), Y1
	ADDQ    $32, R8
	ADDQ    $32, R9

convert:
	// Convert the low and the high 8 pixels of each lane.
	VMOVDQU    (SI), Y11
	VPUNPCKLBW Y14, Y0, Y2
	VPUNPCKLBW Y14, Y1, Y3
	VPUNPCKLBW Y14, Y11, Y6
	PIXELS(Y4, Y5, Y8)
	VPUNPCKHBW Y14, Y0, Y2
	VPUNPCKHBW Y14, Y1, Y3
	VPUNPCKHBW Y14, Y11, Y6
	PIXELS(Y0, Y9, Y10)
	VPACKUSWB  Y0, Y4, Y0
	VPACKUSWB  Y9, Y5, Y1
	VPACKUSWB  Y10, Y8, Y2

	// Interleave red, green, blue and 255.
	VPUNPCKLBW Y1, Y0, Y3
	VPUNPCKHBW Y1, Y0, Y4
	VPUNPCKLBW Y15, Y2, Y5
	VPUNPCKHBW Y15, Y2, Y6
	VPUNPCKLWD Y5, Y3, Y0
	VPUNPCKHWD Y5, Y3, Y1
	VPUNPCKLWD Y6, Y4, Y2
	VPUNPCKHWD Y6, Y4, Y3
	VPERM2I128 $0x20, Y1, Y0, Y4
	VPERM2I128 $0x20, Y3, Y2, Y5
	VPERM2I128 $0x31, Y1, Y0, Y6
	VPERM2I128 $0x31, Y3, Y2, Y7
	VMOVDQU    Y4, (DI)
	VMOVDQU    Y5, 32(DI)
	VMOVDQU    Y6, 64(DI)
	VMOVDQU    Y7, 96(DI)
	ADDQ       $32, SI
	ADDQ       $128, DI
	DECQ       CX
	JNZ        loop
	VZEROUPPER
	RET
