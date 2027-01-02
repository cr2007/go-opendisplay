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

#define SECOND(table, width, size) \
	MOVQ BX, CX                             \
	SHRQ $width, CX                         \
	ANDL $((1<<(const_maxLen-width))-1), CX \
	SHRL $const_baseShift, AX               \
	ADDL CX, AX                             \
	ANDL $(size-1), AX                      \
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

// The literals, three entries with no refill between them, then a length and its distance.
#define LITERALS \
	LEAQ reader_in(R12), SI                 \
	MOVQ reader_inLim(R12), R9              \
	ADDQ SI, R9                             \
	ADDQ reader_pos(R12), SI                \
	MOVQ reader_bits(R12), BX               \
	MOVQ reader_nb(R12), DX                 \
	REFILL                                  \
	ENTRY(reader_lit, const_litWidth)       \
loop:                                       \
	CMPQ SI, R9                             \
	JHI  full                               \
	CMPQ DI, R10                            \
	JHI  full                               \
	TESTB $const_literals, AX               \
	JZ    long                              \
	PUT                                     \
	ENTRY(reader_lit, const_litWidth)       \
	TESTB $const_literals, AX               \
	JZ    long                              \
	PUT                                     \
	ENTRY(reader_lit, const_litWidth)       \
	TESTB $const_literals, AX               \
	JZ    long                              \
literal:                                    \
	PUT                                     \
	ENTRY(reader_lit, const_litWidth)       \
	REFILL                                  \
	JMP loop                                \
long:                                       \
	TESTL $(const_link|const_end|const_bad), AX \
	JNZ   rare                              \
length:                                     \
	VALUE(R8)                               \
	ENTRY(reader_dist, const_distWidth)     \
	REFILL                                  \
	TESTL $(const_link|const_end|const_bad), AX \
	JNZ   far                               \
distance:                                   \
	VALUE(R14)

// The codes with a second table, the end and the faults. AX gets the result.
#define RARE \
rare:                                       \
	TESTL AX, AX                            \
	JNS   stop                              \
	SECOND(reader_lit, const_litWidth, const_litSize) \
	TESTB $const_literals, AX               \
	JNZ   literal                           \
	CMPL  AX, $const_bad                    \
	JB    length                            \
stop:                                       \
	TAKE                                    \
	ANDL $(const_end|const_bad), AX         \
	JMP  done                               \
far:                                        \
	TESTL AX, AX                            \
	JNS   fault                             \
	SECOND(reader_dist, const_distWidth, const_distSize) \
	CMPL  AX, $const_bad                    \
	JB    distance                          \
fault:                                      \
	MOVL $const_bad, AX                     \
	JMP  done                               \
full:                                       \
	XORL AX, AX                             \
done:                                       \
	LEAQ reader_in(R12), CX                 \
	SUBQ CX, SI                             \
	MOVQ SI, reader_pos(R12)                \
	MOVQ BX, reader_bits(R12)               \
	ANDL $63, DX                            \
	MOVQ DX, reader_nb(R12)

// A match from R13 to DI, up to R8. Bytes that repeat are copied until the two places
// are 8 bytes apart.
#define COPY \
near:                                       \
	MOVQ (R13), CX                          \
	MOVQ CX, (DI)                           \
	ADDQ R14, DI                            \
	ADDQ R14, R14                           \
	CMPQ R14, $8                            \
	JB   near                               \
copy:                                       \
	MOVQ (R13), CX                          \
	MOVQ CX, (DI)                           \
	MOVQ 8(R13), CX                         \
	MOVQ CX, 8(DI)                          \
	MOVQ 16(R13), CX                        \
	MOVQ CX, 16(DI)                         \
	ADDQ $24, R13                           \
	ADDQ $24, DI                            \
	CMPQ DI, R8                             \
	JB   copy                               \
	MOVQ R8, DI

// func symbolsBMI2(r *reader, out *byte, w, outLim uint) (stop uint32, to uint)
TEXT ·symbolsBMI2(SB), NOSPLIT, $0-48
	MOVQ r+0(FP), R12
	MOVQ out+8(FP), R11
	MOVQ outLim+24(FP), R10
	ADDQ R11, R10
	MOVQ w+16(FP), DI
	ADDQ R11, DI
	LITERALS
	MOVQ DI, R13
	SUBQ R14, R13
	CMPQ R13, R11
	JB   fault
	ENTRY(reader_lit, const_litWidth)
	REFILL
	ADDQ DI, R8
	CMPQ R14, $8
	JAE  copy
	COPY
	JMP  loop

	RARE
	MOVL AX, stop+32(FP)
	SUBQ R11, DI
	MOVQ DI, to+40(FP)
	RET

// func listBMI2(r *reader, b *block) uint32
TEXT ·listBMI2(SB), NOSPLIT, $0-20
	MOVQ r+0(FP), R12
	MOVQ b+8(FP), R13
	MOVQ block_list(R13), CX
	MOVQ block_lits(R13), DI
	ADDQ CX, DI
	MOVQ block_run(R13), R11
	ADDQ CX, R11
	MOVQ block_matches(R13), R10
	// R10 is listPad bytes before the matches: the limit that LITERALS needs for DI.
	LEAQ -const_listPad(R10)(CX*1), R10
	LITERALS
	ENTRY(reader_lit, const_litWidth)
	REFILL
	MOVQ DI, R13
	SUBQ R11, R13
	MOVQ DI, R11
	CMPQ R13, $const_maxRun
	JA   manyrun

emit:
	SHLL $24, R13
	SUBL $3, R8
	SHLL $16, R8
	ORL  R14, R13
	ORL  R8, R13
	SUBQ $4, R10
	MOVL R13, const_listPad(R10)
	JMP  loop

manyrun:
	SUBQ $4, R10
	MOVL $(const_maxRun<<24), const_listPad(R10)
	SUBQ $const_maxRun, R13
	CMPQ R13, $const_maxRun
	JA   manyrun
	JMP  emit

	RARE
	MOVL AX, ret+16(FP)
	MOVQ b+8(FP), R13
	MOVQ block_list(R13), CX
	SUBQ CX, DI
	MOVQ DI, block_lits(R13)
	SUBQ CX, R11
	MOVQ R11, block_run(R13)
	SUBQ CX, R10
	ADDQ $const_listPad, R10
	MOVQ R10, block_matches(R13)
	RET

// func copySSE2(b *block, list, out *byte, w, outLim uint) uint
TEXT ·copySSE2(SB), NOSPLIT, $0-48
	MOVQ b+0(FP), R12
	MOVQ list+8(FP), DX
	MOVQ block_matAt(R12), R10
	ADDQ DX, R10
	MOVQ block_matches(R12), R9
	ADDQ DX, R9
	MOVQ block_litAt(R12), SI
	ADDQ DX, SI
	MOVQ out+16(FP), R11
	MOVQ w+24(FP), DI
	ADDQ R11, DI
	MOVQ outLim+32(FP), BX
	ADDQ R11, BX
	JMP  next

loop:
	SUBQ $4, R10
	MOVL (R10), AX
	MOVL AX, CX
	SHRL $24, CX
	MOVOU (SI), X0
	MOVOU X0, (DI)
	CMPL CX, $16
	JA   longrun

run:
	ADDQ CX, SI
	ADDQ CX, DI
	MOVWLZX AX, R14
	SHRL $16, AX
	MOVBLZX AX, R8
	MOVQ DI, R13
	SUBQ R14, R13
	CMPQ R13, R11
	JB   fault
	LEAQ 3(DI)(R8*1), R8
	CMPQ R14, $8
	JAE  copy
	TESTL R14, R14
	JZ    next
	COPY

next:
	CMPQ R10, R9
	JLS  done
	CMPQ DI, BX
	JLS  loop

done:
	SUBQ R11, DI
	MOVQ DI, ret+40(FP)
	SUBQ DX, R10
	MOVQ R10, block_matAt(R12)
	SUBQ DX, SI
	MOVQ SI, block_litAt(R12)
	RET

fault:
	MOVQ $0, ret+40(FP)
	RET

longrun:
	XORL R13, R13

more:
	MOVOU 16(SI)(R13*1), X0
	MOVOU X0, 16(DI)(R13*1)
	ADDQ $16, R13
	LEAQ 16(R13), R14
	CMPQ R14, CX
	JB   more
	JMP  run
