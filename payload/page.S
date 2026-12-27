/* The web page and the root certificates, carried inside the payload. */
    .section .rodata
    .globl page_start, page_end, ca_start, ca_end
page_start:
    .incbin PAGE_FILE
page_end:
    .byte 0
    .balign 16
ca_start:
    .incbin CA_FILE
    .byte 0
ca_end:
    .byte 0

    .section .note.GNU-stack,"",%progbits
