#pragma once

#include <stddef.h>
#include <stdint.h>

#ifndef APP_VERSION /* the Makefile takes it from ../VERSION */
#define APP_VERSION "dev"
#endif
#define APP_PORT    9777
#define URL_CAP     1024
#define MAX_LINES   32

/* ---- log.c ---- */
void   log_open(const char *path);
void   app_log(const char *fmt, ...) __attribute__((format(printf, 1, 2)));
size_t log_tail(char *out, size_t cap);

/* ---- conf.c ---- */
typedef struct {
    char server[256];      /* API + proxy, e.g. https://host:26491 */
    char http_server[256]; /* plain http address for the "http" route */
    char key[128];
    char host_ip[64];      /* optional: connect here instead of asking DNS */
    char pin[65];          /* tls_verify off: the server's public key seen while pairing, sha256 */
    int  tls_verify;
    int  open_browser;
    int  remote;           /* the server's page may start installs here */
    int  lines;            /* connections at once for one file, 1 to MAX_LINES */
} conf_t;

void conf_load(const char *path);
void conf_get(conf_t *out);
int  conf_set(const conf_t *in); /* 0, or -1 when it could not be saved */
int  conf_apply(conf_t *c, const char *name, const char *value); /* -1: bad value */

/* ---- client.c ---- */
typedef struct client client_t;

typedef struct {
    int      status;
    int64_t  length;             /* -1 when not given */
    char     range[96];          /* Content-Range */
    char     type[96];
    char     modified[64];
    int      keep;               /* the server leaves the connection open */
    char     cert[65];           /* sha256 of the server's public key, "" on http */
} reply_t;

int       client_global_init(void);
/* Sends one request and reads the reply's head. NULL on failure, reason in err. */
client_t *client_open(const char *method, const char *base, const char *path,
                      const char *headers, const char *body, const conf_t *c,
                      reply_t *r, char *err, size_t errcap);
int       client_read(client_t *c, void *buf, size_t n); /* >0, 0 at the end, -1 */
void      client_close(client_t *c);

/* The same connection once more, after a body read to its end. */
int       client_reusable(const client_t *c);
int       client_again(client_t *c, const char *method, const char *path, const char *headers, reply_t *r); /* 0, or -1: close it */
void      client_abort(client_t *c); /* from another thread: its reads fail from now on */

/* ---- fetch.c ---- */
/* client_open for GET and HEAD, on a connection left from before if there is one; client_done keeps it. */
client_t *client_get(const char *method, const char *path, const char *headers, const conf_t *c, reply_t *r, char *err, size_t errcap);
void      client_done(client_t *c, const conf_t *conf);
/* Hands bytes at … at+total-1 of a file to sink, in order, over conf->lines connections, going on after
 * breaks. Returns how many; fewer than total means err says why, or that sink answered other than 0. */
int64_t   fetch_range(const conf_t *c, const char *path, int64_t at, int64_t total, const char *modified,
                      int (*sink)(void *ctx, const char *b, size_t n), void *ctx, char *err, size_t errcap);

/* ---- homebrew.c ---- */
/* Hands an ELF to the console's own ELF loader. 0, or -1 with the reason in err. */
int    elf_send(const char *base, const char *path, const conf_t *c, char *err, size_t cap);
/* Queues the files behind a link to be copied into dir. */
int    copy_add(const char *path, const char *dir, const char *name, int replace, const conf_t *c, char *err, size_t cap);
void   copy_cancel(int all);
size_t copy_state(char *out, size_t cap); /* JSON */
int    path_ok(const char *p);              /* relative, no "..", nothing odd */
int    folder_ok(const char *p);            /* absolute, on a drive we may write to */
char  *folder_list(const char *p, size_t *len);

/* ---- titles.c ---- */
char  *titles_text(int max_age);            /* what is installed: "ID:version,…"; free it */
void   version_json(const char *b, char out[17]);
void   version_sfo(const char *b, size_t n, char out[17]);

/* ---- main.c ---- */
size_t json_str(char *out, size_t cap, const char *s);

/* ---- sys_ps5.c / sys_host.c ---- */
extern const char *const SYS_DATA_DIR;
extern const char *const SYS_HOMEBREW_DIR;
extern const char *const SYS_DRIVES[]; /* NULL-ended */
extern const char *const SYS_APP_DIRS[];  /* installed games; NULL-ended, like the next */
extern const char *const SYS_META_DIRS[]; /* what the system knows about them */
extern const int SYS_IS_HOST;            /* the test build on a PC */
extern const char *const SYS_GAMES_DIR;   /* on the drive games go to */
int  sys_drive_there(const char *path);
int  sys_elf_port(void);
long long sys_free_bytes(const char *path);
void sys_boot(void);                       /* privileges; logs what it found */
void sys_notify(const char *text);
void sys_open_browser(const char *url);
int  sys_lan_ip(char *out, size_t cap);
int  sys_install_init(void);               /* 0 or Sony's code */
int  sys_install(const char *url, const char *name);
void sys_random(void *p, size_t n);

/* ---- page.S ---- */
extern const char page_start[], page_end[];
extern const char ca_start[], ca_end[]; /* PEM, NUL-terminated */
