//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// AX entry, BX bits, DX their count, SI input, DI output, CX scratch
#define REFILL \
	SHLXQ DX, (SI), CX                      \
	ORQ CX, BX                              \
	MOVL DX, CX                             \
	NOTL CX                                 \
	SHRL $3, CX                             \
	ANDL $7, CX                             \
	ADDQ CX, SI                             \
	ORL $56, DX

#define ENTRY(table, width) \
	MOVL $width, CX                         \
	BZHIL CX, BX, AX                        \
	MOVL table(R12)(AX*4), AX

#define SECOND(table, width) \
	MOVQ BX, CX                             \
	SHRQ $width, CX                         \
	ANDL $((1<<(const_maxLen-width))-1), CX \
	SHRL $const_baseShift, AX               \
	ADDL CX, AX                             \
	ANDL $(const_tableSize-1), AX           \
	MOVL table(R12)(AX*4), AX

#define TAKE \
	SHRXQ AX, BX, BX                        \
	SUBL AX, DX

#define PUT \
	TAKE                                    \
	MOVL AX, CX                             \
	SHRL $8, CX                             \
	MOVL CX, (DI)                           \
	SHRL $6, AX                             \
	ANDL $3, AX                             \
	ADDQ AX, DI

#define VALUE(to) \
	BZHIQ AX, BX, CX                        \
	MOVL AX, to                             \
	SHRL $8, to                             \
	SHRXQ to, CX, CX                        \
	MOVL AX, to                             \
	SHRL $const_baseShift, to               \
	ADDQ CX, to                             \
	TAKE

// func symbolsBMI2(d *decoder, out *byte) uint32
TEXT ·symbolsBMI2(SB), NOSPLIT, $0-20
	MOVQ d+0(FP), R12
	MOVQ out+8(FP), R11
	LEAQ decoder_in(R12), SI
	MOVQ decoder_inLim(R12), R9
	ADDQ SI, R9
	ADDQ decoder_pos(R12), SI
	MOVQ decoder_outLim(R12), R10
	ADDQ R11, R10
	MOVQ decoder_w(R12), DI
	ADDQ R11, DI
	MOVQ decoder_bits(R12), BX
	MOVQ decoder_nb(R12), DX
	REFILL
	ENTRY(decoder_lit, const_litWidth)

loop:
	CMPQ SI, R9
	JHI  full
	CMPQ DI, R10
	JHI  full

	// up to three entries of literals
	TESTB $const_literals, AX
	JZ    long
	PUT
	ENTRY(decoder_lit, const_litWidth)
	TESTB $const_literals, AX
	JZ    long
	PUT
	ENTRY(decoder_lit, const_litWidth)
	TESTB $const_literals, AX
	JZ    long

literal:
	PUT
	ENTRY(decoder_lit, const_litWidth)
	REFILL
	JMP loop

long:
	TESTL $(const_link|const_end|const_bad), AX
	JNZ   rare

length:
	VALUE(R8)
	ENTRY(decoder_dist, const_distWidth)
	REFILL
	TESTL $(const_link|const_end|const_bad), AX
	JNZ   far

distance:
	VALUE(R14)
	MOVQ DI, R13
	SUBQ R14, R13
	CMPQ R13, R11
	JB   fault
	ENTRY(decoder_lit, const_litWidth)
	REFILL
	ADDQ DI, R8
	CMPQ R14, $8
	JB   near

copy:
	MOVQ (R13), CX
	MOVQ CX, (DI)
	MOVQ 8(R13), CX
	MOVQ CX, 8(DI)
	MOVQ 16(R13), CX
	MOVQ CX, 16(DI)
	ADDQ $24, R13
	ADDQ $24, DI
	CMPQ DI, R8
	JB   copy
	MOVQ R8, DI
	JMP  loop

	// the bytes repeat: copy them until the two places are 8 bytes apart
near:
	MOVQ (R13), CX
	MOVQ CX, (DI)
	ADDQ R14, DI
	ADDQ R14, R14
	CMPQ R14, $8
	JB   near
	JMP  copy

rare:
	TESTL AX, AX
	JNS   stop
	SECOND(decoder_lit, const_litWidth)
	TESTB $const_literals, AX
	JNZ   literal
	CMPL  AX, $const_bad
	JB    length

stop:
	TAKE
	ANDL $(const_end|const_bad), AX
	JMP  done

far:
	TESTL AX, AX
	JNS   fault
	SECOND(decoder_dist, const_distWidth)
	CMPL  AX, $const_bad
	JB    distance

fault:
	MOVL $const_bad, AX
	JMP  done

full:
	XORL AX, AX

done:
	MOVL AX, ret+16(FP)
	LEAQ decoder_in(R12), CX
	SUBQ CX, SI
	MOVQ SI, decoder_pos(R12)
	SUBQ R11, DI
	MOVQ DI, decoder_w(R12)
	MOVQ BX, decoder_bits(R12)
	ANDL $63, DX
	MOVQ DX, decoder_nb(R12)
	RET
