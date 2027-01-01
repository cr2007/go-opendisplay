//go:build !purego

#include "go_asm.h"
#include "textflag.h"

DATA rowNum<>+0(SB)/8, $255.0
DATA rowNum<>+8(SB)/8, $4096.5
DATA rowNum<>+16(SB)/8, $0x0000F80000000000
DATA rowNum<>+24(SB)/8, $0x0000070000000000
GLOBL rowNum<>(SB), RODATA|NOPTR, $32

DATA rowShift<>+0(SB)/8, $32
DATA rowShift<>+8(SB)/8, $37
DATA rowShift<>+16(SB)/8, $42
DATA rowShift<>+24(SB)/8, $64
GLOBL rowShift<>(SB), RODATA|NOPTR, $32

DATA rowWords<>+0(SB)/8, $0x8005800580058005
DATA rowWords<>+8(SB)/8, $0x8005800580058005
DATA rowWords<>+16(SB)/8, $0x800D800D800D800D
DATA rowWords<>+24(SB)/8, $0x800D800D800D800D
GLOBL rowWords<>(SB), RODATA|NOPTR, $32

#define colors 128
#define low 136
#define step 144

// The next pixel if entry k wins this one.
#define NEXT(k) \
	VSUBPD  (k*32)(R12), Y0, Y2 \
	VMULPD  Y13, Y2, Y2         \
	VADDPD  Y1, Y2, Y2          \
	VMAXPD  Y14, Y2, Y2         \
	VMINPD  Y15, Y2, Y2         \
	VMOVAPD Y2, (k*32)(BX)

// func rowAVX2(a *rowArgs)
// Y0 is the pixel, and Y1 the next one without the error of this one.
TEXT ·rowAVX2(SB), NOSPLIT, $184-8
	MOVQ         a+0(FP), AX
	LEAQ         31(SP), BX
	ANDQ         $~31, BX
	MOVQ         rowArgs_colors(AX), CX
	MOVQ         CX, colors(BX)
	MOVQ         rowArgs_low(AX), CX
	MOVQ         CX, low(BX)
	MOVQ         rowArgs_step(AX), R14
	MOVQ         R14, step(BX)
	LEAQ         (R14)(R14*2), R14
	SHLQ         $3, R14
	MOVQ         rowArgs_x(AX), R13
	MOVQ         rowArgs_n(AX), R15
	LEAQ         (R13)(R13*2), DX
	MOVQ         rowArgs_sums(AX), SI
	LEAQ         (SI)(DX*8), SI
	MOVQ         rowArgs_errs(AX), R8
	LEAQ         (R8)(DX*8), R8
	MOVQ         rowArgs_out(AX), DI
	MOVQ         rowArgs_snap(AX), R9
	MOVQ         rowArgs_block(AX), R10
	MOVQ         rowArgs_forms(AX), R11
	MOVQ         rowArgs_pal(AX), R12
	VBROADCASTSD rowArgs_w1(AX), Y13
	VBROADCASTSD rowArgs_w2(AX), Y12
	VMOVUPD      rowArgs_c(AX), Y0
	VMOVUPD      rowArgs_b(AX), Y1
	VXORPD       Y14, Y14, Y14
	VBROADCASTSD rowNum<>+0(SB), Y15
	VBROADCASTSD rowNum<>+8(SB), Y11
	VPBROADCASTQ rowNum<>+16(SB), Y10
	VPBROADCASTQ rowNum<>+24(SB), Y9
	VMOVDQU      rowShift<>(SB), Y8
	VMOVDQU      rowWords<>+0(SB), X7
	VMOVDQU      rowWords<>+16(SB), X6
	MOVQ         rowArgs_w(AX), DX
	TESTQ        DX, DX
	JGE          resume

loop:
	CMPW (R9)(R13*2), $0
	JNE  ink
	CMPQ colors(BX), $2
	JEQ  two
	NEXT(3)
	NEXT(2)

two:
	NEXT(1)
	NEXT(0)

	// The entry of the block of the rounded colour.
	VADDPD       Y11, Y0, Y3
	VPAND        Y10, Y3, Y4
	VPSRLVQ      Y8, Y4, Y4
	VEXTRACTI128 $1, Y4, X5
	VMOVQ        X4, AX
	VPEXTRQ      $1, X4, DX
	VMOVQ        X5, CX
	ADDQ         R10, AX
	ADDQ         DX, AX
	MOVWLZX      (AX)(CX*1), DX

	// Stop if a channel is too near to a half.
	VPSLLQ    $24, Y3, Y4
	VPCMPEQQ  Y14, Y4, Y4
	VMOVMSKPD Y4, AX
	TESTL     $7, AX
	JNE       stop
	CMPL      DX, colors(BX)
	JCC       mixed

won:
	MOVB    DX, (DI)(R13*1)
	SHLL    $5, DX
	VSUBPD  (R12)(DX*1), Y0, Y4
	VMOVAPD (BX)(DX*1), Y0

next:
	VEXTRACTF128 $1, Y4, X5
	VMOVUPD      X4, (R8)
	VMOVSD       X5, 16(R8)
	VMULPD       Y12, Y4, Y1
	ADDQ         R14, SI
	ADDQ         R14, R8
	VADDPD       (SI)(R14*1), Y1, Y1
	ADDQ         step(BX), R13
	DECQ         R15
	JNE          loop

stop:
	MOVQ    a+0(FP), AX
	MOVQ    R13, rowArgs_x(AX)
	MOVQ    R15, rowArgs_n(AX)
	VMOVUPD Y0, rowArgs_c(AX)
	VMOVUPD Y1, rowArgs_b(AX)
	VZEROUPPER
	RET

mixed:
	// The lowest lane of the form.
	IMULQ        $blockForm__size, DX
	ADDQ         R11, DX
	VPAND        Y9, Y3, Y3
	VEXTRACTI128 $1, Y3, X2
	VPSHUFB      X7, X3, X5
	VPSHUFB      X6, X3, X4
	VPSHUFB      X7, X2, X2
	VPMULLW      (blockForm_lane+16)(DX), X5, X5
	VPMULLW      (blockForm_lane+32)(DX), X4, X4
	VPMULLW      (blockForm_lane+48)(DX), X2, X2
	VPADDW       (blockForm_lane+0)(DX), X5, X5
	VPADDW       X4, X2, X2
	VPADDW       X5, X2, X2
	VPHMINPOSUW  X2, X5
	VMOVD        X5, AX
	ANDL         low(BX), AX

	// Stop if a second lane is in the gap.
	VPBROADCASTW X5, X5
	VPSUBW       X5, X2, X2
	VPBROADCASTW blockForm_gap(DX), X4
	VPSUBUSW     X4, X2, X2
	VPCMPEQW     X14, X2, X2
	VPMOVMSKB    X2, CX
	BLSRL        CX, CX
	BLSRL        CX, CX
	JNE          stop
	MOVL         AX, DX
	JMP          won

ink:
	MOVWLZX (R9)(R13*2), DX
	DECL    DX
	MOVB    DX, (DI)(R13*1)
	VMOVUPD X14, (R8)
	VMOVSD  X14, 16(R8)
	VMAXPD  Y14, Y1, Y0
	VMINPD  Y15, Y0, Y0
	ADDQ    R14, SI
	ADDQ    R14, R8
	VMOVUPD (SI)(R14*1), Y1
	ADDQ    step(BX), R13
	DECQ    R15
	JNE     loop
	JMP     stop

resume:
	// Entry DX wins the pixel at which the last call stopped.
	MOVB   DX, (DI)(R13*1)
	SHLL   $5, DX
	VSUBPD (R12)(DX*1), Y0, Y4
	VMULPD Y13, Y4, Y0
	VADDPD Y1, Y0, Y0
	VMAXPD Y14, Y0, Y0
	VMINPD Y15, Y0, Y0
	JMP    next

// func sumAVX2(sums *float64, pix *uint8, taps *tapRow, ntaps, n int)
TEXT ·sumAVX2(SB), NOSPLIT, $0-40
	MOVQ sums+0(FP), DI
	MOVQ pix+8(FP), SI
	MOVQ taps+16(FP), R8
	MOVQ ntaps+24(FP), R9
	MOVQ n+32(FP), R10
	SHLQ $5, R9
	ADDQ R8, R9
	XORL AX, AX

values:
	VPMOVZXBD (SI)(AX*1), X0
	VPMOVZXBD 4(SI)(AX*1), X1
	VPMOVZXBD 8(SI)(AX*1), X2
	VPMOVZXBD 12(SI)(AX*1), X3
	VCVTDQ2PD X0, Y0
	VCVTDQ2PD X1, Y1
	VCVTDQ2PD X2, Y2
	VCVTDQ2PD X3, Y3
	MOVQ      R8, DX

tap:
	MOVQ         tapRow_errs(DX), CX
	VBROADCASTSD tapRow_w(DX), Y8
	VMULPD       (CX)(AX*8), Y8, Y4
	VMULPD       32(CX)(AX*8), Y8, Y5
	VMULPD       64(CX)(AX*8), Y8, Y6
	VMULPD       96(CX)(AX*8), Y8, Y7
	VADDPD       Y4, Y0, Y0
	VADDPD       Y5, Y1, Y1
	VADDPD       Y6, Y2, Y2
	VADDPD       Y7, Y3, Y3
	ADDQ         $tapRow__size, DX
	CMPQ         DX, R9
	JNE          tap
	VMOVUPD      Y0, (DI)(AX*8)
	VMOVUPD      Y1, 32(DI)(AX*8)
	VMOVUPD      Y2, 64(DI)(AX*8)
	VMOVUPD      Y3, 96(DI)(AX*8)
	ADDQ         $16, AX
	CMPQ         AX, R10
	JLT          values
	VZEROUPPER
	RET
