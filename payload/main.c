/* delos-ps payload: a small web page on the console that lists the packages on
 * your delos-ps server and asks the system to install one of them by its URL.
 *
 * Three ways for the bytes to get here (the point of this proof of concept):
 *   http   the system downloads from the server over plain http
 *   https  the system downloads from the server over https
 *   proxy  the system downloads from this payload on 127.0.0.1, and this
 *          payload fetches from the server (https, its own TLS, resumes)
 */
#include "app.h"

#include <arpa/inet.h>
#include <errno.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <pthread.h>
#include <signal.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

#define REQ_CAP     (16 * 1024)
#define MAX_CONNS   48

static char            nonce[33];
static atomic_int      conns, proxying;
static pthread_mutex_t install_lock = PTHREAD_MUTEX_INITIALIZER;
static atomic_int      init_state; /* 0 starting, 1 ready, 2 failed */
static atomic_int      init_code;

/* ---------- small helpers ---------- */

typedef struct {
    int  fd;
    int  local;
    char method[8];
    char path[URL_CAP];
    char query[512];
    char head[REQ_CAP];
    char body[32 * 1024];
} req_t;

static int send_all(int fd, const void *p, size_t n) {
    const char *b = p;
    while (n) {
        ssize_t r = send(fd, b, n, MSG_NOSIGNAL);
        if (r < 0 && errno == EINTR) continue;
        if (r <= 0) return -1;
        b += r;
        n -= (size_t)r;
    }
    return 0;
}

static void reply(req_t *q, int status, const char *type, const void *body, size_t n) {
    char h[512];
    int m = snprintf(h, sizeof h,
                     "HTTP/1.1 %d %s\r\nContent-Type: %s\r\nContent-Length: %zu\r\nCache-Control: no-store\r\n"
                     "X-Content-Type-Options: nosniff\r\nX-Frame-Options: DENY\r\nConnection: close\r\n\r\n",
                     status, status < 300 ? "OK" : "Error", type, n);
    if (send_all(q->fd, h, (size_t)m) == 0 && strcmp(q->method, "HEAD") != 0) send_all(q->fd, body, n);
}

static void reply_text(req_t *q, int status, const char *s) {
    reply(q, status, "text/plain; charset=utf-8", s, strlen(s));
}

static int header(const char *head, const char *name, char *out, size_t cap) {
    size_t n = strlen(name);
    for (const char *l = strstr(head, "\r\n"); l; l = strstr(l, "\r\n")) {
        l += 2;
        if (strncasecmp(l, name, n) == 0 && l[n] == ':') {
            l += n + 1;
            while (*l == ' ' || *l == '\t') l++;
            size_t k = strcspn(l, "\r\n");
            if (k >= cap) return -1;
            memcpy(out, l, k);
            out[k] = 0;
            return 1;
        }
    }
    *out = 0;
    return 0;
}

static int hexval(int c) {
    return c >= '0' && c <= '9' ? c - '0' : c >= 'a' && c <= 'f' ? c - 'a' + 10
         : c >= 'A' && c <= 'F' ? c - 'A' + 10 : -1;
}

/* One value out of a=b&c=d, decoded. 1 found, 0 not there, -1 too long. */
static int form(const char *s, const char *name, char *out, size_t cap) {
    size_t n = strlen(name);
    *out = 0;
    while (*s) {
        size_t len = strcspn(s, "&");
        if (len > n && !strncmp(s, name, n) && s[n] == '=') {
            size_t o = 0;
            for (size_t i = n + 1; i < len; i++) {
                int c = (unsigned char)s[i];
                if (c == '+') c = ' ';
                else if (c == '%' && i + 2 < len && hexval(s[i + 1]) >= 0 && hexval(s[i + 2]) >= 0) {
                    c = hexval(s[i + 1]) << 4 | hexval(s[i + 2]);
                    i += 2;
                }
                if (!c || o + 1 >= cap) return -1;
                out[o++] = (char)c;
            }
            out[o] = 0;
            return 1;
        }
        if (len == n + 1 && !strncmp(s, name, n) && s[n] == '=') return 1;
        s += len;
        if (*s) s++;
    }
    return 0;
}

static int only(const char *s, const char *set) { return *s && s[strspn(s, set)] == 0; }

size_t json_str(char *out, size_t cap, const char *s) {
    size_t o = 0;
    for (; *s && o + 8 < cap; s++) {
        unsigned char c = (unsigned char)*s;
        if (c == '"' || c == '\\') { out[o++] = '\\'; out[o++] = (char)c; }
        else if (c < 0x20) o += (size_t)snprintf(out + o, cap - o, "\\u%04x", c);
        else out[o++] = (char)c;
    }
    out[o] = 0;
    return o;
}

/* ---------- talking to the server ---------- */

static void auth_header(const conf_t *c, char *out, size_t cap) {
    snprintf(out, cap, "Authorization: Bearer %s\r\n", c->key);
}

/* Passes one API call through and copies the answer. */
static void pass_api(req_t *q, const char *method, const char *path) {
    conf_t c;
    conf_get(&c);
    char h[256], err[256] = "";
    auth_header(&c, h, sizeof h);
    reply_t r;
    client_t *up = client_open(method, c.server, path, h, !strcmp(method, "POST") ? "" : NULL, &c, &r, err, sizeof err);
    if (!up) {
        app_log("server: %s", err);
        reply_text(q, 502, err);
        return;
    }
    size_t cap = 64 * 1024, n = 0;
    char *b = malloc(cap);
    int k = -1;
    while (b && (k = client_read(up, b + n, cap - n)) > 0) {
        n += (size_t)k;
        if (n == cap) {
            if (cap >= 32u << 20) { k = -1; break; }
            char *nb = realloc(b, cap *= 2);
            if (!nb) { k = -1; break; }
            b = nb;
        }
    }
    client_close(up);
    if (!b || k < 0) reply_text(q, 502, "the server's answer was cut short");
    else reply(q, r.status, *r.type ? r.type : "application/octet-stream", b, n);
    free(b);
}

static int to_installer(void *fd, const char *b, size_t n) { return send_all(*(int *)fd, b, n); }

/* GET/HEAD /p/<nonce>/dl/<token>/<name>: this console only. The file comes over several
 * connections (fetch.c), which go on by themselves after a break, so the system's
 * installer sees one steady download. */
static void proxy(req_t *q, const char *path) {
    conf_t c;
    conf_get(&c);
    char want[96], h[160] = "", err[256] = "";
    if (header(q->head, "Range", want, sizeof want) < 0) want[0] = 0;
    const char *name = strrchr(path, '/');
    app_log("proxy: %s range=%s %s", q->method, *want ? want : "-", name ? name : "");
    if (*want) snprintf(h, sizeof h, "Range: %s\r\n", want);

    /* Size and range first; the bytes are asked for in pieces after that. The installer comes
     * back for range after range, so the size is only asked once in a while: a file that has
     * changed, or a link that was cancelled, shows in the pieces. */
    static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
    static struct { char path[URL_CAP], modified[64]; int64_t size; time_t at; } seen;
    reply_t r;
    long long from = -1, to = -1;
    int got = sscanf(want, "bytes=%lld-%lld", &from, &to), known = 0;
    pthread_mutex_lock(&lock);
    if (got >= 1 && from >= 0 && from < seen.size && (got == 1 || to >= from) && time(NULL) - seen.at < 30 && !strcmp(seen.path, path) && !strchr(want, ',')) {
        if (got == 1 || to >= seen.size) to = seen.size - 1;
        memset(&r, 0, sizeof r);
        r.status = 206;
        r.length = to - from + 1;
        snprintf(r.range, sizeof r.range, "bytes %lld-%lld/%lld", from, to, (long long)seen.size);
        memcpy(r.modified, seen.modified, sizeof r.modified);
        known = 1;
    }
    pthread_mutex_unlock(&lock);
    client_t *up = NULL;
    for (int i = 0; i < 4 && !up && !known; i++) {
        if (i) sleep(1);
        up = client_get("HEAD", path, h, &c, &r, err, sizeof err);
    }
    if (!up && !known) {
        app_log("proxy: %s", err);
        reply_text(q, 502, err);
        return;
    }
    client_done(up, &c);
    if (!known) {
        const char *all = strchr(r.range, '/');
        pthread_mutex_lock(&lock);
        seen.size = r.status == 200 ? r.length : r.status == 206 && all ? strtoll(all + 1, NULL, 10) : 0;
        seen.at = time(NULL);
        snprintf(seen.path, sizeof seen.path, "%s", path);
        memcpy(seen.modified, r.modified, sizeof seen.modified);
        pthread_mutex_unlock(&lock);
    }
    int64_t at = 0, total = r.length;
    int good = r.status == 200 || r.status == 206;
    if (good && total < 0) { reply_text(q, 502, "the server did not say how large the file is"); return; }
    if (r.status == 206) at = strtoll(r.range + strcspn(r.range, "0123456789"), NULL, 10);
    if (!good) total = 0;
    char head[768];
    int m = snprintf(head, sizeof head,
                     "HTTP/1.1 %d %s\r\nContent-Type: application/octet-stream\r\nAccept-Ranges: bytes\r\n"
                     "Connection: close\r\nContent-Length: %lld\r\n",
                     r.status, r.status == 206 ? "Partial Content" : r.status == 200 ? "OK" : "Error", (long long)total);
    if (*r.range) m += snprintf(head + m, sizeof head - (size_t)m, "Content-Range: %s\r\n", r.range);
    if (*r.modified) m += snprintf(head + m, sizeof head - (size_t)m, "Last-Modified: %s\r\n", r.modified);
    m += snprintf(head + m, sizeof head - (size_t)m, "\r\n");
    if (send_all(q->fd, head, (size_t)m) != 0 || !total || !strcmp(q->method, "HEAD")) {
        if (!good) app_log("proxy: the server answered HTTP %d", r.status);
        return;
    }
    struct timeval t0, t1;
    gettimeofday(&t0, NULL);
    int64_t done = fetch_range(&c, path, at, total, r.modified, to_installer, &q->fd, err, sizeof err);
    gettimeofday(&t1, NULL);
    double secs = (double)(t1.tv_sec - t0.tv_sec) + (double)(t1.tv_usec - t0.tv_usec) / 1e6;
    app_log("proxy: %s %lld of %lld KB in %.1f s, %.1f MB/s, up to %d connections%s%s", name ? name : "", (long long)(done / 1024),
            (long long)(total / 1024), secs, secs > 0 ? (double)done / 1e6 / secs : 0.0, c.lines, done < total ? ": " : "",
            done < total ? (*err ? err : "the installer had enough") : "");
}

/* ---------- installing ---------- */

static void *init_worker(void *arg) {
    (void)arg;
    int rc = sys_install_init();
    atomic_store(&init_code, rc);
    atomic_store(&init_state, rc == 0 ? 1 : 2);
    app_log("install service: %s (0x%08x)", rc == 0 ? "ready" : "failed", (unsigned)rc);
    return NULL;
}

typedef struct {
    char path[URL_CAP];
    char title_id[80];
    char title[256];
} link_t;

/* Asks the server for a link to an item. 0, or -1 with the reason in err. */
static int get_link(const conf_t *c, const char *id, const char *how, link_t *l, char *err, size_t cap) {
    char h[256], body[128], ans[2048];
    auth_header(c, h, sizeof h);
    snprintf(body, sizeof body, "id=%s&route=%s", id, how);
    reply_t r;
    size_t n = 0;
    int k = 0;
    client_t *up = client_open("POST", c->server, "/api/link", h, body, c, &r, err, cap);
    if (!up) return -1;
    while (n < sizeof ans - 1 && (k = client_read(up, ans + n, sizeof ans - 1 - n)) > 0) n += (size_t)k;
    client_close(up);
    ans[n] = 0;
    if (k < 0 || r.status != 200) {
        ans[strcspn(ans, "\r\n")] = 0;
        snprintf(err, cap, "server: HTTP %d %.180s", r.status, ans);
        return -1;
    }
    /* path \n title id \n title \n */
    char *line[3] = { ans, "", "" }, *p = ans;
    for (int i = 0; i < 3 && p; i++) {
        line[i] = p;
        if ((p = strchr(p, '\n'))) *p++ = 0;
    }
    if (strncmp(line[0], "/dl/", 4) != 0 || strlen(line[0]) >= sizeof l->path || strlen(line[1]) >= sizeof l->title_id) {
        snprintf(err, cap, "the server gave a link this payload cannot use");
        return -1;
    }
    strcpy(l->path, line[0]);
    strcpy(l->title_id, line[1]);
    snprintf(l->title, sizeof l->title, "%s", *line[2] ? line[2] : "delos-ps");
    return 0;
}

static int item_id(req_t *q, char id[40]) {
    if (form(q->body, "id", id, 40) == 1 && only(id, "0123456789abcdef")) return 0;
    reply_text(q, 400, "bad request");
    return -1;
}

/* http://<private IPv4>:<port>/f/<32 hex>/<name>.pkg: what the Windows app offers, and nothing else. */
static int lan_file(const char *u) {
    unsigned a, b, c, d, port;
    int n = 0;
    char id[33];
    if (sscanf(u, "http://%3u.%3u.%3u.%3u:%5u/f/%32[0-9a-f]/%n", &a, &b, &c, &d, &port, id, &n) != 6 || !n || strlen(id) != 32) return 0;
    if (a > 255 || b > 255 || c > 255 || d > 255 || !port || port > 65535) return 0;
    if (!(a == 10 || (a == 172 && b >= 16 && b < 32) || (a == 192 && b == 168) || (a == 127 && SYS_IS_HOST))) return 0;
    const char *name = u + n;
    size_t len = strlen(name);
    return len > 4 && len <= 84 && strspn(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._-") == len && !strcmp(name + len - 4, ".pkg");
}

/* Hands one package to the system. HTTP status; out is what to answer, *rc Sony's code (0 = taken). */
static int install_item(const char *id, const char *route, const char *lan_url, const char *lan_title, char *out, size_t cap, int *rc) {
    *rc = -1;
    conf_t c;
    conf_get(&c);
    const char *base;
    char local[300];
    if (!strcmp(route, "proxy")) {
        snprintf(local, sizeof local, "http://127.0.0.1:%d/p/%s", APP_PORT, nonce);
        base = local;
    } else if (!strcmp(route, "https")) {
        base = c.server;
        if (strncmp(base, "https://", 8)) { snprintf(out, cap, "the server address is not https"); return 400; }
    } else if (!strcmp(route, "http")) {
        /* The server answers http and https on the same port. */
        if (!strncmp(c.server, "https://", 8) && !*c.http_server && !strchr(c.server + 8, ':')) {
            snprintf(out, cap, "set the plain http address first");
            return 400;
        }
        if (*c.http_server) snprintf(local, sizeof local, "%.255s", c.http_server);
        else if (!strncmp(c.server, "https://", 8)) snprintf(local, sizeof local, "http://%.247s", c.server + 8);
        else snprintf(local, sizeof local, "%.255s", c.server);
        base = local;
    } else if (!strcmp(route, "lan") && lan_url && lan_file(lan_url)) {
        base = "";
    } else {
        snprintf(out, cap, "unknown route");
        return 400;
    }
    if (atomic_load(&init_state) != 1) {
        snprintf(out, cap, "%s", atomic_load(&init_state) == 0 ? "the install service is still starting"
                                                              : "the install service did not start, see the log");
        return 503;
    }
    if (pthread_mutex_trylock(&install_lock) != 0) {
        snprintf(out, cap, "another install is being handed over, try again in a moment");
        return 409;
    }
    static link_t l; /* static, like url: the system may read these after the call returns */
    static char   url[URL_CAP + 300];
    int status = 200;
    int linked = 0;
    if (lan_url) {
        snprintf(l.title, sizeof l.title, "%s", lan_title);
        snprintf(l.path, sizeof l.path, "%s", lan_url);
        *l.title_id = 0;
    } else linked = get_link(&c, id, route, &l, out, cap);
    if (linked != 0) {
        app_log("install: %s", out);
        status = 502;
    } else {
        snprintf(url, sizeof url, "%s%s", base, l.path);
        app_log("install: %.200s (%s) route=%s", l.title, l.title_id, route);
        *rc = sys_install(url, l.title);
        app_log("install: rc=0x%08x", (unsigned)*rc);
        snprintf(out, cap, "{\"ok\":%s,\"code\":\"0x%08x\"}", *rc == 0 ? "true" : "false", (unsigned)*rc);
    }
    pthread_mutex_unlock(&install_lock);
    return status;
}

static void install(req_t *q) {
    char id[40], route[8], out[256];
    int rc;
    if (item_id(q, id) != 0) return;
    if (form(q->body, "route", route, sizeof route) != 1) { reply_text(q, 400, "bad request"); return; }
    int status = install_item(id, route, NULL, NULL, out, sizeof out, &rc);
    if (status == 200) reply(q, 200, "application/json", out, strlen(out));
    else reply_text(q, status, out);
}

/* ---------- orders from the server's page ---------- */

static void form_text(char *out, size_t cap, const char *s) {
    static const char hex[] = "0123456789ABCDEF";
    size_t o = 0;
    for (; *s && o + 4 < cap; s++) {
        unsigned char ch = (unsigned char)*s;
        if ((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')) out[o++] = (char)ch;
        else { out[o++] = '%'; out[o++] = hex[ch >> 4]; out[o++] = hex[ch & 15]; }
    }
    out[o] = 0;
}

/* Asks the server in a long poll, telling it what is installed and how much room there is.
 * The only order there is, is to install a package: from that server, or by the route "lan"
 * from the user's PC on this network, whose address the server passes on. */
static void *remote_main(void *arg) {
    (void)arg;
    int told = 0;
    for (;;) {
        conf_t c;
        conf_get(&c);
        if (!*c.server || !*c.key) { sleep(3); continue; }
        char h[256], err[256] = "", ans[1024], ip[64] = "";
        auth_header(&c, h, sizeof h);
        char *have = titles_text(60);
        size_t cap = (have ? strlen(have) : 0) + 256;
        if (sys_lan_ip(ip, sizeof ip) != 0) *ip = 0;
        char *body = malloc(cap);
        reply_t r;
        client_t *up = NULL;
        size_t n = 0;
        int k;
        if (body) {
            snprintf(body, cap, "v=" APP_VERSION "&free=%lld&remote=%d&lan=%s&have=%s", sys_free_bytes(SYS_GAMES_DIR), c.remote, ip, have ? have : "");
            up = client_open("POST", c.server, "/api/console/poll", h, body, &c, &r, err, sizeof err);
        }
        free(have);
        free(body);
        while (up && n < sizeof ans - 1 && (k = client_read(up, ans + n, sizeof ans - 1 - n)) > 0) n += (size_t)k;
        client_close(up);
        ans[n] = 0;
        if (!up || (r.status != 200 && r.status != 204)) {
            if (!told) app_log("orders: %s", up ? "the server doesn't take part (an older version, or not paired)" : err);
            told = 1;
            sleep(up ? 30 : 10);
            continue;
        }
        told = 0;
        char order[40], id[40], route[8], url[256] = "", title[128] = "";
        if (r.status != 200) continue;
        int lines = sscanf(ans, "%39[0-9a-f]\n%39[0-9a-f]\n%7[a-z]\n%255[^\n]\n%127[^\n]", order, id, route, url, title);
        int lan = lines >= 3 && !strcmp(route, "lan");
        if (lines < (lan ? 5 : 3)) { sleep(5); continue; }
        if (!c.remote) continue;
        app_log("orders: the server's page asks to install %s by %s%s%s", id, route, lan ? " " : "", lan ? url : "");
        char out[256], text[800], done[1000];
        int rc = -1, status = install_item(id, route, lan ? url : NULL, title, out, sizeof out, &rc);
        if (status == 200 && rc != 0) snprintf(out, sizeof out, "the console refused (0x%08x)", (unsigned)rc);
        if (status == 200 && rc == 0) sys_notify("Delos PS\nAn install was started from your PC or the server's page");
        form_text(text, sizeof text, status == 200 && rc == 0 ? "" : out);
        snprintf(done, sizeof done, "id=%s&ok=%d&text=%s", order, status == 200 && rc == 0, text);
        client_close(client_open("POST", c.server, "/api/console/done", h, done, &c, &r, err, sizeof err));
    }
    return NULL;
}

/* Payloads go to the ELF loader, app folders and ROMs are copied. */
static void homebrew(req_t *q, int run) {
    char id[40], err[256] = "";
    if (item_id(q, id) != 0) return;
    conf_t c;
    conf_get(&c);
    link_t l;
    int rc = get_link(&c, id, run ? "send" : "copy", &l, err, sizeof err);
    if (rc == 0) {
        app_log("%s: %.200s", run ? "run" : "copy", l.title);
        int rom = !strncmp(l.title_id, "rom:", 4);
        char dir[512] = "", yes[4];
        if (run) rc = elf_send(c.server, l.path, &c, err, sizeof err);
        else if (rom) {
            /* A ROM goes where the user says, an app to the homebrew folder. */
            if (form(q->body, "dir", dir, sizeof dir) != 1 || !folder_ok(dir)) {
                reply_text(q, 400, "that folder can't be used: choose one under /data or on a USB drive");
                return;
            }
        } else if (path_ok(l.title_id) && !strchr(l.title_id, '/') && l.title_id[0] != '.')
            snprintf(dir, sizeof dir, "%s/%s", SYS_HOMEBREW_DIR, l.title_id);
        else {
            reply_text(q, 502, "the folder's name cannot be used");
            return;
        }
        if (!run) rc = copy_add(l.path, dir, l.title, !rom || form(q->body, "replace", yes, sizeof yes) == 1, &c, err, sizeof err);
    }
    if (rc != 0) {
        app_log("%s: %s", run ? "run" : "copy", err);
        reply_text(q, 502, err);
        return;
    }
    reply_text(q, 200, "ok");
}

/* ---------- pairing ---------- */

static pthread_mutex_t pair_lock = PTHREAD_MUTEX_INITIALIZER;
static char            pair_secret[96];

/* One small POST to the server without a key. Returns the HTTP status, 0 on failure. */
static int post_small(const conf_t *c, const char *path, const char *body, char *ans, size_t cap, char *err, size_t errcap,
                      char cert[65]) {
    reply_t r;
    client_t *up = client_open("POST", c->server, path, NULL, body, c, &r, err, errcap);
    memcpy(cert, r.cert, sizeof r.cert);
    if (!up) return 0;
    size_t n = 0;
    int k = 0;
    while (n < cap - 1 && (k = client_read(up, ans + n, cap - 1 - n)) > 0) n += (size_t)k;
    client_close(up);
    ans[n] = 0;
    return r.status;
}

/* Asks the server for a code to show. The user types it on the server's page. */
static void pair_start(req_t *q) {
    conf_t c;
    conf_get(&c);
    c.pin[0] = 0; /* pairing is when a server nobody vouches for is taken as the right one */
    char ans[512] = "", err[256] = "", name[48], body[96], cert[65];
    if (form(q->body, "name", name, sizeof name) != 1 || !only(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789 -_")) strcpy(name, "PS5");
    for (char *p = name; *p; p++) if (*p == ' ') *p = '+';
    snprintf(body, sizeof body, "name=%s", name);
    int st = post_small(&c, "/api/pair/start", body, ans, sizeof ans, err, sizeof err, cert);
    char *code = strchr(ans, '\n');
    if (st == 200 && code) {
        *code++ = 0;
        code[strcspn(code, "\r\n")] = 0;
        if (only(code, "0123456789") && only(ans, "0123456789abcdef") && strlen(ans) < sizeof pair_secret) {
            pthread_mutex_lock(&pair_lock);
            strcpy(pair_secret, ans);
            pthread_mutex_unlock(&pair_lock);
            if (!c.tls_verify) memcpy(c.pin, cert, sizeof c.pin);
            conf_set(&c);
            reply_text(q, 200, code);
            return;
        }
    }
    if (!*err) snprintf(err, sizeof err, "the server said HTTP %d (is this a delos-ps server?)", st);
    app_log("pair: %s", err);
    reply_text(q, 502, err);
}

/* 202 while waiting, 200 once the key is here and saved. */
static void pair_poll(req_t *q) {
    char body[128], ans[256], err[256] = "", cert[65];
    pthread_mutex_lock(&pair_lock);
    int have = *pair_secret != 0;
    snprintf(body, sizeof body, "secret=%s", pair_secret);
    pthread_mutex_unlock(&pair_lock);
    if (!have) { reply_text(q, 410, "not pairing"); return; }
    conf_t c;
    conf_get(&c);
    int st = post_small(&c, "/api/pair/poll", body, ans, sizeof ans, err, sizeof err, cert);
    if (st == 202) { reply_text(q, 202, "waiting"); return; }
    if (st == 0) { reply_text(q, 502, err); return; }
    pthread_mutex_lock(&pair_lock);
    *pair_secret = 0;
    pthread_mutex_unlock(&pair_lock);
    ans[strcspn(ans, "\r\n")] = 0;
    if (st != 200 || conf_apply(&c, "key", ans) != 0) { reply_text(q, 410, "the code has expired"); return; }
    if (conf_set(&c) != 0) app_log("pair: the key could not be saved to disk");
    app_log("paired with the server");
    reply_text(q, 200, "ok");
}

/* ---------- the console's own API ---------- */

static void state(req_t *q) {
    conf_t c;
    conf_get(&c);
    char s[600], hs[600], ip[200], out[2048];
    json_str(s, sizeof s, c.server);
    json_str(hs, sizeof hs, c.http_server);
    json_str(ip, sizeof ip, c.host_ip);
    int n = snprintf(out, sizeof out,
                     "{\"version\":\"" APP_VERSION "\",\"server\":\"%s\",\"http_server\":\"%s\",\"host_ip\":\"%s\","
                     "\"has_key\":%s,\"tls_verify\":%d,\"open_browser\":%d,\"lines\":%d,\"remote\":%d,\"free\":%lld,\"install\":%d,\"install_code\":\"0x%08x\","
                     "\"proxying\":%d}",
                     s, hs, ip, *c.key ? "true" : "false", c.tls_verify, c.open_browser, c.lines, c.remote, sys_free_bytes(SYS_GAMES_DIR), atomic_load(&init_state),
                     (unsigned)atomic_load(&init_code), atomic_load(&proxying));
    reply(q, 200, "application/json", out, (size_t)n);
}

static void save_config(req_t *q) {
    static const char *const names[] = { "server", "http_server", "key", "host_ip", "tls_verify", "open_browser", "lines", "remote" };
    conf_t c;
    conf_get(&c);
    for (size_t i = 0; i < sizeof names / sizeof *names; i++) {
        char v[256], msg[64];
        int f = form(q->body, names[i], v, sizeof v);
        if (f == 0 || (f == 1 && !*v && !strcmp(names[i], "key"))) continue; /* an empty key keeps the old one */
        if (f < 0 || conf_apply(&c, names[i], v) != 0) {
            snprintf(msg, sizeof msg, "bad value: %s", names[i]);
            reply_text(q, 400, msg);
            return;
        }
    }
    if (conf_set(&c) != 0) reply_text(q, 500, "in use now, but could not be saved to disk");
    else reply_text(q, 200, "ok");
}

/* ?t=CUSA00001,PPSA00002 -> ["CUSA00001"] */
static void installed(req_t *q) {
    char *t = titles_text(5);
    reply_text(q, 200, t ? t : "");
    free(t);
}

/* ---------- requests ---------- */

/* Only an IP address or localhost: a web site that points its own name at the
 * console (DNS rebinding) is turned away. */
static int host_ok(const char *head) {
    char h[128];
    if (header(head, "Host", h, sizeof h) != 1) return 0;
    h[strcspn(h, ":")] = 0;
    return !strcmp(h, "localhost") || only(h, "0123456789.");
}

static int read_request(req_t *q) {
    size_t n = 0;
    char *end;
    for (;;) {
        ssize_t r = recv(q->fd, q->head + n, sizeof q->head - 1 - n, 0);
        if (r <= 0) return -1;
        n += (size_t)r;
        q->head[n] = 0;
        if ((end = strstr(q->head, "\r\n\r\n"))) break;
        if (n + 1 >= sizeof q->head) return -1;
    }
    size_t body_at = (size_t)(end + 4 - q->head), have = n - body_at;
    char len[24];
    char target[URL_CAP + 512];
    if (sscanf(q->head, "%7s %1535s", q->method, target) != 2) return -1;
    char *qm = strchr(target, '?');
    if (qm) *qm++ = 0;
    if (strlen(target) >= sizeof q->path || (qm && strlen(qm) >= sizeof q->query)) return -1;
    strcpy(q->path, target);
    strcpy(q->query, qm ? qm : "");
    size_t want = header(q->head, "Content-Length", len, sizeof len) == 1 ? strtoul(len, NULL, 10) : 0;
    if (want >= sizeof q->body || have > want) return -1;
    memcpy(q->body, q->head + body_at, have);
    while (have < want) {
        ssize_t r = recv(q->fd, q->body + have, want - have, 0);
        if (r <= 0) return -1;
        have += (size_t)r;
    }
    q->body[want] = 0;
    end[2] = 0; /* the head alone from here on */
    return 0;
}

static void route(req_t *q) {
    int get = !strcmp(q->method, "GET") || !strcmp(q->method, "HEAD"), post = !strcmp(q->method, "POST");
    const char *p = q->path;

    if (!host_ok(q->head)) { reply_text(q, 403, "open this page by the console's IP address"); return; }

    if (get && !strncmp(p, "/p/", 3)) {
        size_t n = strlen(nonce);
        if (!q->local || strncmp(p + 3, nonce, n) != 0 || strncmp(p + 3 + n, "/dl/", 4) != 0) {
            reply_text(q, 403, "not for you");
            return;
        }
        atomic_fetch_add(&proxying, 1);
        proxy(q, p + 3 + n);
        atomic_fetch_sub(&proxying, 1);
        return;
    }
    if (get && !strcmp(p, "/")) { reply(q, 200, "text/html; charset=utf-8", page_start, (size_t)(page_end - page_start)); return; }
    if (get && !strcmp(p, "/api/state")) { state(q); return; }
    if (get && (!strcmp(p, "/api/library") || !strcmp(p, "/api/transfers"))) { pass_api(q, "GET", p); return; }
    if (get && !strncmp(p, "/api/icon/", 10) && only(p + 10, "0123456789abcdef")) { pass_api(q, "GET", p); return; }
    if (get && !strncmp(p, "/api/meta/", 10) && only(p + 10, "0123456789abcdef")) { pass_api(q, "GET", p); return; }
    if (get && !strcmp(p, "/api/copy")) {
        char b[4096];
        reply(q, 200, "application/json", b, copy_state(b, sizeof b));
        return;
    }
    if (get && !strcmp(p, "/api/log")) {
        char *b = malloc(48 * 1024);
        if (b) reply(q, 200, "text/plain; charset=utf-8", b, log_tail(b, 48 * 1024));
        free(b);
        return;
    }
    if (post) {
        /* A page from another site cannot add this header without asking first. */
        char x[8];
        if (header(q->head, "X-Delos", x, sizeof x) != 1) { reply_text(q, 403, "missing X-Delos header"); return; }
        if (!strcmp(p, "/api/config")) { save_config(q); return; }
        if (!strcmp(p, "/api/install")) { install(q); return; }
        if (!strcmp(p, "/api/folders")) {
            char dir[512];
            size_t n;
            if (form(q->body, "p", dir, sizeof dir) < 0 || (*dir && !folder_ok(dir))) { reply_text(q, 400, "not a folder to look in"); return; }
            char *b = folder_list(dir, &n);
            if (b) reply(q, 200, "application/json", b, n);
            free(b);
            return;
        }
        if (!strcmp(p, "/api/run")) { homebrew(q, 1); return; }
        if (!strcmp(p, "/api/copy")) { homebrew(q, 0); return; }
        if (!strcmp(p, "/api/copy/cancel")) { copy_cancel(strstr(q->body, "all=1") != NULL); reply_text(q, 200, "ok"); return; }
        if (!strcmp(p, "/api/cancel")) {
            char key[40], path[96];
            if (form(q->body, "key", key, sizeof key) != 1 || !only(key, "0123456789abcdef")) { reply_text(q, 400, "bad request"); return; }
            snprintf(path, sizeof path, "/api/transfers/%s/cancel", key);
            pass_api(q, "POST", path);
            return;
        }
        if (!strcmp(p, "/api/installed")) { installed(q); return; }
        if (!strcmp(p, "/api/pair/start")) { pair_start(q); return; }
        if (!strcmp(p, "/api/pair/poll")) { pair_poll(q); return; }
        if (!strcmp(p, "/api/quit")) {
            reply_text(q, 200, "bye");
            app_log("stopped by request");
            shutdown(q->fd, SHUT_RDWR);
            close(q->fd);
            _exit(0);
        }
    }
    reply_text(q, 404, "not found");
}

static void *serve(void *arg) {
    req_t *q = arg;
    if (read_request(q) == 0) route(q);
    shutdown(q->fd, SHUT_WR);
    close(q->fd);
    free(q);
    atomic_fetch_sub(&conns, 1);
    return NULL;
}

/* ---------- start ---------- */

static int listen_on(void) {
    int fd = socket(AF_INET, SOCK_STREAM, 0), one = 1;
    if (fd < 0) return -1;
    setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
    struct sockaddr_in a;
    memset(&a, 0, sizeof a);
    a.sin_family = AF_INET;
    a.sin_port = htons(APP_PORT);
    a.sin_addr.s_addr = htonl(INADDR_ANY);
    if (bind(fd, (struct sockaddr *)&a, sizeof a) != 0 || listen(fd, 32) != 0) {
        close(fd);
        return -1;
    }
    return fd;
}

/* An older copy still running is asked to leave. */
static int take_port(void) {
    int fd = listen_on();
    for (int i = 0; fd < 0 && i < 20; i++) {
        if (i == 0) {
            conf_t none = { 0 };
            char base[48], err[128];
            reply_t r;
            snprintf(base, sizeof base, "http://127.0.0.1:%d", APP_PORT);
            client_close(client_open("POST", base, "/api/quit", "X-Delos: 1\r\n", "", &none, &r, err, sizeof err));
        }
        usleep(250 * 1000);
        fd = listen_on();
    }
    return fd;
}

int main(void) {
    signal(SIGPIPE, SIG_IGN);
    sys_boot();
    mkdir(SYS_DATA_DIR, 0755);
    char path[256];
    snprintf(path, sizeof path, "%s/config.txt", SYS_DATA_DIR);
    conf_load(path);

    int ls = take_port();
    if (ls < 0) {
        app_log("port %d is taken (%s)", APP_PORT, strerror(errno));
        sys_notify("Delos PS: could not open its port");
        return 1;
    }
    snprintf(path, sizeof path, "%s/log.txt", SYS_DATA_DIR);
    log_open(path);
    app_log("delos-ps payload " APP_VERSION);

    unsigned char rnd[16];
    sys_random(rnd, sizeof rnd);
    for (int i = 0; i < 16; i++) snprintf(nonce + i * 2, 3, "%02x", rnd[i]);
    if (client_global_init() != 0) app_log("tls: could not start, https will not work");

    pthread_attr_t at;
    pthread_attr_init(&at);
    pthread_attr_setdetachstate(&at, PTHREAD_CREATE_DETACHED);
    pthread_attr_setstacksize(&at, 512 * 1024);
    pthread_t t;
    if (pthread_create(&t, &at, init_worker, NULL) != 0) atomic_store(&init_state, 2);

    if (pthread_create(&t, &at, remote_main, NULL) != 0) app_log("orders: could not start");

    char ip[64] = "", msg[160];
    if (sys_lan_ip(ip, sizeof ip) != 0) snprintf(ip, sizeof ip, "<PS5 IP>");
    snprintf(msg, sizeof msg, "Delos PS " APP_VERSION "\nhttp://%s:%d", ip, APP_PORT);
    sys_notify(msg);
    app_log("open http://%s:%d", ip, APP_PORT);
    conf_t c;
    conf_get(&c);
    if (c.open_browser) {
        snprintf(msg, sizeof msg, "http://127.0.0.1:%d/", APP_PORT);
        sys_open_browser(msg);
    }

    for (;;) {
        struct sockaddr_in peer;
        socklen_t pl = sizeof peer;
        int fd = accept(ls, (struct sockaddr *)&peer, &pl);
        if (fd < 0) {
            /* Rest mode takes the network away and can leave the listener dead. */
            if (errno == EINTR || errno == ECONNABORTED) continue;
            app_log("accept: %s, opening the port again", strerror(errno));
            close(ls);
            while ((ls = listen_on()) < 0) sleep(1);
            continue;
        }
        struct timeval rt = { .tv_sec = 20 }, st = { .tv_sec = 600 }; /* the installer may pause for long */
        setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &rt, sizeof rt);
        setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &st, sizeof st);
        req_t *q = atomic_load(&conns) < MAX_CONNS ? calloc(1, sizeof *q) : NULL;
        if (!q) { close(fd); continue; }
        q->fd = fd;
        q->local = (ntohl(peer.sin_addr.s_addr) >> 24) == 127;
        atomic_fetch_add(&conns, 1);
        if (pthread_create(&t, &at, serve, q) != 0) {
            atomic_fetch_sub(&conns, 1);
            close(fd);
            free(q);
        }
    }
}
