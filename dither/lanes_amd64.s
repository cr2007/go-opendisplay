//go:build !purego

#include "go_asm.h"
#include "textflag.h"

#define FOUR(name, v) \
	DATA name<>+0(SB)/8, v  \
	DATA name<>+8(SB)/8, v  \
	DATA name<>+16(SB)/8, v \
	DATA name<>+24(SB)/8, v \
	GLOBL name<>(SB), RODATA|NOPTR, $32

#define TWO(name, a, b) \
	DATA name<>+0(SB)/8, a  \
	DATA name<>+8(SB)/8, b  \
	DATA name<>+16(SB)/8, a \
	DATA name<>+24(SB)/8, b \
	GLOBL name<>(SB), RODATA|NOPTR, $32

FOUR(laneZero, $0)
FOUR(laneTop, $255.0)
FOUR(laneLess, $0x3FDFFFFFFFFFFFFF)
FOUR(laneSmall, $0x3C30000000000000)
FOUR(laneByte, $0x000000FF000000FF)
DATA laneColumn<>+0(SB)/8, $0x0B030A0209010800
DATA laneColumn<>+8(SB)/8, $0x0F070E060D050C04
GLOBL laneColumn<>(SB), RODATA|NOPTR, $16

DATA laneGreen<>+0(SB)/8, $0x0080808080808080
DATA laneGreen<>+8(SB)/8, $0x0180808080808080
DATA laneGreen<>+16(SB)/8, $0x0280808080808080
DATA laneGreen<>+24(SB)/8, $0x0380808080808080
DATA laneGreen<>+32(SB)/8, $0x0480808080808080
DATA laneGreen<>+40(SB)/8, $0x0580808080808080
DATA laneGreen<>+48(SB)/8, $0x0680808080808080
DATA laneGreen<>+56(SB)/8, $0x0780808080808080
GLOBL laneGreen<>(SB), RODATA|NOPTR, $64

DATA lanePixel<>+0(SB)/8, $0x8005040380020100
DATA lanePixel<>+8(SB)/8, $0x800B0A0980080706
DATA lanePixel<>+16(SB)/8, $0x8009080780060504
DATA lanePixel<>+24(SB)/8, $0x800F0E0D800C0B0A
GLOBL lanePixel<>(SB), RODATA|NOPTR, $32

// The bytes of one channel of eight lanes, as Go rounds them, in words.
#define ROUND(v, w, x, y) \
	VADDPD      Y14, v, y  \
	VADDPD      Y14, w, Y9 \
	VCVTTPD2DQY y, x       \
	VCVTTPD2DQY Y9, X9     \
	VPACKSSDW   X9, x, x

// The bytes of green, and of blue and red, in the halves of Y6.
#define BYTES \
	VMOVUPD     laneLess<>(SB), Y14    \
	ROUND(Y0, Y3, X6, Y6)              \
	ROUND(Y1, Y4, X7, Y7)              \
	ROUND(Y2, Y5, X8, Y8)              \
	VPACKUSWB   X6, X8, X6             \
	VPSHUFB     laneColumn<>(SB), X6, X6 \
	VPACKUSWB   X7, X7, X7             \
	VINSERTI128 $1, X7, Y6, Y8

// The green limits of two lanes, in the high byte of each half.
#define LIMITS(i, j, x) \
	MOVWLZX (laneArgs_at+2*i)(BX), AX \
	MOVWLZX (laneArgs_at+2*j)(BX), CX \
	VMOVSD  (R10)(AX*1), x            \
	VMOVHPD (R10)(CX*1), x, x

// The winners: the high bit of a lane in Y7 and Y8 is set for white.
#define MATCH \
	VMOVDQU      X6, laneArgs_at(BX)          \
	VMOVDQU      Y8, 192(R8)                  \
	VPBROADCASTQ X7, Y7                       \
	VPSHUFB      laneGreen<>+0(SB), Y7, Y10   \
	VPSHUFB      laneGreen<>+32(SB), Y7, Y14  \
	LIMITS(0, 1, X7)                          \
	LIMITS(2, 3, X15)                         \
	LIMITS(4, 5, X8)                          \
	LIMITS(6, 7, X9)                          \
	VINSERTI128  $1, X15, Y7, Y7              \
	VINSERTI128  $1, X9, Y8, Y8               \
	VPAVGB       Y10, Y7, Y7                  \
	VPAVGB       Y14, Y8, Y8                  \
	VSHUFPS      $0xDD, Y8, Y7, Y9            \
	VMOVDQU      Y9, 224(R8)                  \
	VMOVMSKPS    Y9, AX                       \
	MOVB         AX, (DI)

// The error of one channel of four lanes. An ink is not a number, and gets 0.
#define ERROR(v, white) \
	VMAXPD    laneZero<>(SB), v, v \
	VMINPD    laneTop<>(SB), v, v  \
	VSUBPD    laneTop<>(SB), v, Y9 \
	VBLENDVPD white, Y9, v, v

#define SAME(v, at) \
	VPXOR at(R8), v, Y9 \
	VPOR  Y9, Y15, Y15

// The sums of one channel of four lanes, from the pixels in p.
#define SUMS(p, at) \
	VPAND       laneByte<>(SB), p, X10   \
	VCVTDQ2PD   X10, Y10                 \
	VFMADD231PD at(R9)(R14*4), Y13, Y10  \
	VFMADD231PD at(R9)(R12*1), Y12, Y10  \
	VFMADD231PD at(R9)(R14*2), Y11, Y10  \
	VFMADD231PD at(R9)(R14*1), Y12, Y10  \
	VFMADD231PD at(R9), Y13, Y10         \
	VORPD       Y9, Y10, Y10             \
	VMOVUPD     Y10, at(R15)

#define FOURSUMS(p, at) \
	VPSRAD    $31, p, X9   \
	VPMOVSXDQ X9, Y9       \
	SUMS(p, at)            \
	VPSRLD    $8, p, p     \
	SUMS(p, (at+32))       \
	VPSRLD    $8, p, p     \
	SUMS(p, (at+64))

// The sums of the next pixel of each lane.
#define PIXEL \
	LEAQ    (SI)(R11*2), AX          \
	LEAQ    (AX)(R11*1), CX          \
	VMOVD   (SI), X6                 \
	VPINSRD $1, (SI)(R11*1), X6, X6  \
	VPINSRD $2, (AX)(R11*2), X6, X6  \
	VPINSRD $3, (CX)(R11*2), X6, X6  \
	VMOVD   (AX), X14                \
	VPINSRD $1, (CX), X14, X14       \
	VPINSRD $2, (AX)(R11*4), X14, X14 \
	VPINSRD $3, (CX)(R11*4), X14, X14 \
	FOURSUMS(X6, 0)                  \
	FOURSUMS(X14, 96)                \
	ADDQ    laneArgs_pixel(BX), SI   \
	ADDQ    R14, R9                  \
	ADDQ    R14, R15

// The next value of one channel of four lanes.
#define NEXT(v, at) \
	VMOVUPD     at(DX), Y10             \
	VFMADD213PD at(R13), Y12, Y10       \
	VFMADD213PD Y10, Y11, v

// The values of the next column.
#define COLUMN \
	MOVQ R8, DX                 \
	SUBQ R14, DX                \
	NEXT(Y0, 0)                 \
	NEXT(Y1, 32)                \
	NEXT(Y2, 64)                \
	NEXT(Y3, 96)                \
	NEXT(Y4, 128)               \
	NEXT(Y5, 160)               \
	ADDQ R14, R8                \
	ADDQ R14, R13

// The errors of a column.
#define ERRORS \
	ERROR(Y0, Y7)               \
	ERROR(Y1, Y7)               \
	ERROR(Y2, Y7)               \
	ERROR(Y3, Y8)               \
	ERROR(Y4, Y8)               \
	ERROR(Y5, Y8)

// Store the errors, and go to the next winners.
#define KEEP \
	VMOVUPD Y0, 0(R8)           \
	VMOVUPD Y1, 32(R8)          \
	VMOVUPD Y2, 64(R8)          \
	VMOVUPD Y3, 96(R8)          \
	VMOVUPD Y4, 128(R8)         \
	VMOVUPD Y5, 160(R8)         \
	ADDQ    laneArgs_win(BX), DI

#define START \
	MOVQ         a+0(FP), BX             \
	MOVQ         laneArgs_cur(BX), R8    \
	MOVQ         laneArgs_sums(BX), R13  \
	MOVQ         laneArgs_wins(BX), DI   \
	MOVQ         laneArgs_limits(BX), R10 \
	MOVQ         laneArgs_step(BX), R14  \
	MOVQ         $0x3FD0000000000000, AX \
	VMOVQ        AX, X11                 \
	VPBROADCASTQ X11, Y11                \
	MOVQ         $0x3FC0000000000000, AX \
	VMOVQ        AX, X12                 \
	VPBROADCASTQ X12, Y12                \
	VMOVUPD      0(R8), Y0               \
	VMOVUPD      32(R8), Y1              \
	VMOVUPD      64(R8), Y2              \
	VMOVUPD      96(R8), Y3              \
	VMOVUPD      128(R8), Y4             \
	VMOVUPD      160(R8), Y5

// func lanesAVX2(a *laneArgs)
TEXT ·lanesAVX2(SB), NOSPLIT, $0-8
	START
	MOVQ         laneArgs_prev(BX), R9
	MOVQ         laneArgs_px(BX), SI
	MOVQ         laneArgs_part(BX), R11
	LEAQ         (R14)(R14*2), R12
	MOVQ         $0x3FB0000000000000, AX
	VMOVQ        AX, X13
	VPBROADCASTQ X13, Y13
	MOVQ         R13, R15
	PIXEL
	PIXEL
	JMP          next

loop:
	BYTES
	MATCH
	PIXEL
	ERRORS
	KEEP
	DECQ    laneArgs_n(BX)
	JEQ     done

next:
	COLUMN
	JMP  loop

done:
	VZEROUPPER
	RET

// func againAVX2(a *laneArgs)
TEXT ·againAVX2(SB), NOSPLIT, $0-8
	START
	MOVQ laneArgs_n(BX), R15
	XORL SI, SI
	XORL R9, R9
	JMP  next

loop:
	BYTES

	// The same bytes have the same winners.
	VPXOR   192(R8), Y8, Y9
	VPTEST  Y9, Y9
	JNE     other
	VPSHUFD $0x50, 224(R8), Y7
	VPSHUFD $0xFA, 224(R8), Y8

won:
	ERRORS

	// Stop after two pixels with the same errors as before.
	VPXOR   X15, X15, X15
	SAME(Y0, 0)
	SAME(Y1, 32)
	SAME(Y2, 64)
	SAME(Y3, 96)
	SAME(Y4, 128)
	SAME(Y5, 160)
	INCQ    R9
	VPTEST  Y15, Y15
	CMOVQNE SI, R9
	CMPQ    R9, $2
	JEQ     done
	KEEP
	DECQ    R15
	JEQ     done

next:
	COLUMN
	JMP  loop

other:
	MATCH
	JMP won

done:
	MOVQ R15, laneArgs_n(BX)
	VZEROUPPER
	RET

// func pixelsAVX2(px *uint32, pix *uint8, snap *uint16, n int) (ink bool)
TEXT ·pixelsAVX2(SB), NOSPLIT, $0-33
	MOVQ    px+0(FP), DI
	MOVQ    pix+8(FP), SI
	MOVQ    snap+16(FP), R8
	MOVQ    n+24(FP), CX
	VMOVDQU lanePixel<>(SB), Y4
	VPXOR   X5, X5, X5
	VPXOR   X6, X6, X6

eight:
	VMOVDQU     (SI), X0
	VINSERTI128 $1, 8(SI), Y0, Y0
	VPSHUFB     Y4, Y0, Y0
	VPMOVZXWD   (R8), Y1
	VPCMPGTD    Y5, Y1, Y1
	VPOR        Y1, Y6, Y6
	VPOR        Y1, Y0, Y0
	VMOVDQU     Y0, (DI)
	ADDQ        $24, SI
	ADDQ        $16, R8
	ADDQ        $32, DI
	SUBQ        $8, CX
	JNE         eight
	VPTEST      Y6, Y6
	SETNE       ink+32(FP)
	VZEROUPPER
	RET

// func tinyAVX2(errs *float64, n int) bool
TEXT ·tinyAVX2(SB), NOSPLIT, $8-17
	MOVQ    errs+0(FP), SI
	MOVQ    n+8(FP), CX
	VMOVUPD laneSmall<>(SB), Y0

	// Mask all exceptions, clear their flags, and make tiny products 0.
	STMXCSR mode-8(SP)
	MOVL    $0x9F80, now-4(SP)
	LDMXCSR now-4(SP)

column:
	VMULPD 0(SI), Y0, Y1
	VMULPD 32(SI), Y0, Y1
	VMULPD 64(SI), Y0, Y1
	VMULPD 96(SI), Y0, Y1
	VMULPD 128(SI), Y0, Y1
	VMULPD 160(SI), Y0, Y1
	ADDQ   $256, SI
	DECQ   CX
	JNE    column

	// The underflow flag.
	STMXCSR now-4(SP)
	LDMXCSR mode-8(SP)
	TESTL   $0x10, now-4(SP)
	SETNE   ret+16(FP)
	VZEROUPPER
	RET

// func winsAVX2(out, wins *uint8, n, lane int)
TEXT ·winsAVX2(SB), NOSPLIT, $0-32
	MOVQ         out+0(FP), DI
	MOVQ         wins+8(FP), SI
	MOVQ         n+16(FP), CX
	VMOVQ        lane+24(FP), X2
	MOVQ         $0x0101010101010101, AX
	VMOVQ        AX, X3
	VPBROADCASTQ X3, Y3
	SUBQ         $32, CX
	XORL         DX, DX

many:
	VMOVDQU (SI)(DX*1), Y0
	VPSRLW  X2, Y0, Y0
	VPAND   Y3, Y0, Y0
	VMOVDQU Y0, (DI)(DX*1)
	ADDQ    $32, DX
	CMPQ    DX, CX
	JLT     many
	VMOVDQU (SI)(CX*1), Y0
	VPSRLW  X2, Y0, Y0
	VPAND   Y3, Y0, Y0
	VMOVDQU Y0, (DI)(CX*1)
	VZEROUPPER
	RET
