/* One file over several connections. A single connection carries at most one receive
 * buffer per round trip, and the console's buffers are small, so to a server far away it
 * stays slow however fast the line is. Here the range is cut into pieces, several are
 * under way at once, and they are handed on in order. Connections are kept for the next
 * piece, so only the first one pays for the handshake. */
#include "app.h"

#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

#define PIECE_MAX   (4 << 20)
#define PIECE_MIN   (512 << 10)
#define MEMORY      (64 << 20) /* waiting pieces of one file, at most */
#define MAX_RESUMES 20
#define IDLE_S      60         /* the server drops idle ones after two minutes */

/* ---- connections waiting for the next request ---- */

static struct { client_t *c; time_t since; conf_t conf; } idle[MAX_LINES];
static pthread_mutex_t idle_lock = PTHREAD_MUTEX_INITIALIZER;

static int same_server(const conf_t *a, const conf_t *b) {
    return !strcmp(a->server, b->server) && !strcmp(a->host_ip, b->host_ip) && !strcmp(a->pin, b->pin) && a->tls_verify == b->tls_verify;
}

static client_t *idle_take(const conf_t *conf) {
    client_t *c = NULL, *old[MAX_LINES];
    int n = 0;
    time_t now = time(NULL);
    pthread_mutex_lock(&idle_lock);
    for (int i = 0; i < MAX_LINES; i++) {
        if (!idle[i].c) continue;
        if (now - idle[i].since > IDLE_S || !same_server(&idle[i].conf, conf)) old[n++] = idle[i].c;
        else if (!c) c = idle[i].c;
        else continue;
        idle[i].c = NULL;
    }
    pthread_mutex_unlock(&idle_lock);
    while (n) client_close(old[--n]);
    return c;
}

void client_done(client_t *c, const conf_t *conf) {
    if (c && client_reusable(c)) {
        pthread_mutex_lock(&idle_lock);
        for (int i = 0; i < MAX_LINES && c; i++) {
            if (idle[i].c) continue;
            idle[i].c = c;
            idle[i].since = time(NULL);
            idle[i].conf = *conf;
            c = NULL;
        }
        pthread_mutex_unlock(&idle_lock);
    }
    client_close(c);
}

client_t *client_get(const char *method, const char *path, const char *headers, const conf_t *conf, reply_t *r, char *err, size_t cap) {
    char h[512];
    snprintf(h, sizeof h, "Connection: keep-alive\r\n%s", headers ? headers : "");
    client_t *c = idle_take(conf);
    if (c && client_again(c, method, path, h, r) == 0) return c;
    client_close(c); /* it had gone stale: a new one */
    return client_open(method, conf->server, path, h, NULL, conf, r, err, cap);
}

/* ---- the pieces ---- */

typedef struct { char *buf; size_t size, got; } piece_t;

typedef struct {
    const conf_t *conf;
    const char   *path, *modified;
    int64_t       at, total;
    size_t        piece;
    int64_t       pieces, next, head; /* next to ask for, next to hand on */
    int           window, stop;
    piece_t       p[MAX_LINES * 3];
    client_t     *on[MAX_LINES];      /* under way, so a stop can cut them off */
    int           lines;
    char          err[256];
    pthread_mutex_t lock;
    pthread_cond_t  moved;
} job_t;

typedef struct { job_t *j; int line; } line_t;

static void fail(job_t *j, const char *why) {
    pthread_mutex_lock(&j->lock);
    if (!j->stop) snprintf(j->err, sizeof j->err, "%s", why);
    j->stop = 1;
    pthread_cond_broadcast(&j->moved);
    pthread_mutex_unlock(&j->lock);
}

static int stopped(job_t *j) {
    pthread_mutex_lock(&j->lock);
    int s = j->stop;
    pthread_mutex_unlock(&j->lock);
    return s;
}

/* 0 when the piece is complete, -1 when the whole job is to end. */
static int fill(job_t *j, int line, piece_t *p, int64_t from) {
    char h[160], err[256];
    int tries = 0;
    /* Our own count: once p->got is complete, the slot can be given to another line at any moment. */
    size_t got = 0;
    const size_t size = p->size;
    char *buf = p->buf;
    while (got < size) {
        if (stopped(j)) return -1;
        if (tries) sleep(tries < 5 ? 1 : 5);
        *err = 0;
        snprintf(h, sizeof h, "X-Delos-Part: 1\r\nRange: bytes=%lld-%lld\r\n", (long long)(from + (int64_t)got), (long long)(from + (int64_t)size - 1));
        reply_t r;
        client_t *c = client_get("GET", j->path, h, j->conf, &r, err, sizeof err);
        if (c && (r.status != 206 || r.length != (int64_t)(size - got) || (*j->modified && strcmp(r.modified, j->modified) != 0))) {
            client_close(c);
            if (r.status == 429 || r.status >= 500) { if (++tries > MAX_RESUMES) { fail(j, "the server keeps refusing"); return -1; } continue; }
            fail(j, r.status == 410 ? "cancelled" : "the file or link changed on the server");
            return -1;
        }
        int n = -1;
        if (c) {
            pthread_mutex_lock(&j->lock);
            int s = j->stop;
            if (!s) j->on[line] = c;
            pthread_mutex_unlock(&j->lock);
            while (!s && got < size && (n = client_read(c, buf + got, size - got)) > 0) {
                pthread_mutex_lock(&j->lock);
                p->got = got += (size_t)n;
                s = j->stop;
                pthread_cond_broadcast(&j->moved);
                pthread_mutex_unlock(&j->lock);
                tries = 0;
            }
            pthread_mutex_lock(&j->lock);
            j->on[line] = NULL;
            pthread_mutex_unlock(&j->lock);
            if (got == size) client_done(c, j->conf);
            else client_close(c);
        }
        if (got < size && ++tries > MAX_RESUMES) {
            fail(j, *err ? err : "the connection keeps dropping");
            return -1;
        }
    }
    return 0;
}

static void *line_main(void *arg) {
    line_t *l = arg;
    job_t *j = l->j;
    for (;;) {
        pthread_mutex_lock(&j->lock);
        while (!j->stop && j->next < j->pieces && j->next >= j->head + j->window) pthread_cond_wait(&j->moved, &j->lock);
        if (j->stop || j->next >= j->pieces) { pthread_mutex_unlock(&j->lock); return NULL; }
        int64_t i = j->next++, off = i * (int64_t)j->piece;
        piece_t *p = &j->p[i % j->window];
        p->got = 0;
        p->size = j->total - off < (int64_t)j->piece ? (size_t)(j->total - off) : j->piece;
        pthread_mutex_unlock(&j->lock);
        if (!p->buf && !(p->buf = malloc(j->piece))) { fail(j, "out of memory"); return NULL; }
        if (fill(j, l->line, p, j->at + off) != 0) return NULL;
    }
}

int64_t fetch_range(const conf_t *conf, const char *path, int64_t at, int64_t total, const char *modified,
                    int (*sink)(void *, const char *, size_t), void *ctx, char *err, size_t cap) {
    static pthread_mutex_t busy = PTHREAD_MUTEX_INITIALIZER; /* a second file at the same time gets one line, not more memory */
    int many = conf->lines > 1 && total >= 2 * PIECE_MIN && pthread_mutex_trylock(&busy) == 0;
    job_t *j = calloc(1, sizeof *j);
    if (!j) { if (many) pthread_mutex_unlock(&busy); snprintf(err, cap, "out of memory"); return 0; }
    pthread_mutex_init(&j->lock, NULL);
    pthread_cond_init(&j->moved, NULL);
    j->conf = conf;
    j->path = path;
    j->modified = modified;
    j->at = at;
    j->total = total;
    int lines = many ? conf->lines : 1;
    j->window = lines + (lines + 1) / 2; /* some to spare, for when the next one due is slow */
    int64_t piece = total / (lines * 2), most = MEMORY / j->window < PIECE_MAX ? MEMORY / j->window : PIECE_MAX;
    j->piece = (size_t)(piece < PIECE_MIN ? PIECE_MIN : piece > most ? most : piece);
    j->pieces = (total + (int64_t)j->piece - 1) / (int64_t)j->piece;
    if (lines > j->pieces) lines = (int)j->pieces;

    pthread_t t[MAX_LINES];
    line_t l[MAX_LINES];
    for (; j->lines < lines; j->lines++) {
        l[j->lines] = (line_t){ j, j->lines };
        if (pthread_create(&t[j->lines], NULL, line_main, &l[j->lines]) != 0) break;
    }
    if (!j->lines) fail(j, "cannot start a thread");

    int64_t done = 0;
    while (j->head < j->pieces) {
        int64_t i = j->head;
        size_t sent = 0;
        for (;;) {
            piece_t *p = &j->p[i % j->window];
            pthread_mutex_lock(&j->lock);
            while (!j->stop && (j->next <= i || p->got <= sent)) pthread_cond_wait(&j->moved, &j->lock);
            int have = j->next > i && p->got > sent;
            size_t got = p->got, size = p->size;
            pthread_mutex_unlock(&j->lock);
            if (!have) goto out; /* stopped, and nothing more of this piece */
            if (sink(ctx, p->buf + sent, got - sent) != 0) { fail(j, ""); goto out; }
            done += (int64_t)(got - sent);
            sent = got;
            if (sent == size) break;
        }
        pthread_mutex_lock(&j->lock);
        j->head++;
        pthread_cond_broadcast(&j->moved);
        pthread_mutex_unlock(&j->lock);
    }
out:
    pthread_mutex_lock(&j->lock);
    if (done < total)
        for (int i = 0; i < j->lines; i++)
            if (j->on[i]) client_abort(j->on[i]);
    pthread_mutex_unlock(&j->lock);
    for (int i = 0; i < j->lines; i++) pthread_join(t[i], NULL);
    if (done < total) snprintf(err, cap, "%s", j->err);
    for (int i = 0; i < j->window; i++) free(j->p[i].buf);
    pthread_cond_destroy(&j->moved);
    pthread_mutex_destroy(&j->lock);
    free(j);
    if (many) pthread_mutex_unlock(&busy);
    return done;
}
