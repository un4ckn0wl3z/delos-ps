#include "app.h"

#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>

/* name=value lines. */
static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
static conf_t cur = { .tls_verify = 1, .lines = 16, .remote = 1 };
static char   file[256];

static int copy(char *dst, size_t cap, const char *v) {
    size_t n = strlen(v);
    if (n >= cap) return -1;
    for (size_t i = 0; i < n; i++)
        if ((unsigned char)v[i] <= ' ' || v[i] == 0x7f) return -1;
    memcpy(dst, v, n + 1);
    return 0;
}

static int copy_base(char *dst, size_t cap, const char *v, int plain_only) {
    if (*v && strncmp(v, "http://", 7) != 0 &&
        (plain_only || strncmp(v, "https://", 8) != 0)) return -1;
    if (copy(dst, cap, v) != 0) return -1;
    size_t n = strlen(dst);
    while (n && dst[n - 1] == '/') dst[--n] = 0;
    return 0;
}

int conf_apply(conf_t *c, const char *name, const char *v) {
    if (!strcmp(name, "server")) return copy_base(c->server, sizeof c->server, v, 0);
    if (!strcmp(name, "http_server")) return copy_base(c->http_server, sizeof c->http_server, v, 1);
    if (!strcmp(name, "key")) return copy(c->key, sizeof c->key, v);
    if (!strcmp(name, "host_ip")) return copy(c->host_ip, sizeof c->host_ip, v);
    if (!strcmp(name, "pin")) return copy(c->pin, sizeof c->pin, v);
    if (!strcmp(name, "tls_verify")) { c->tls_verify = atoi(v) != 0; return 0; }
    if (!strcmp(name, "open_browser")) { c->open_browser = atoi(v) != 0; return 0; }
    if (!strcmp(name, "remote")) { c->remote = atoi(v) != 0; return 0; }
    if (!strcmp(name, "lines")) {
        int n = atoi(v);
        if (n < 1 || n > MAX_LINES) return -1;
        c->lines = n;
        return 0;
    }
    return 0; /* an unknown name is not an error */
}

void conf_load(const char *path) {
    snprintf(file, sizeof file, "%s", path);
    FILE *f = fopen(file, "r");
    if (!f) return;
    char line[512];
    pthread_mutex_lock(&lock);
    while (fgets(line, sizeof line, f)) {
        line[strcspn(line, "\r\n")] = 0;
        char *eq = strchr(line, '=');
        if (!eq || line[0] == '#') continue;
        *eq = 0;
        if (conf_apply(&cur, line, eq + 1) != 0) app_log("config: bad value for %s", line);
    }
    pthread_mutex_unlock(&lock);
    fclose(f);
}

void conf_get(conf_t *out) {
    pthread_mutex_lock(&lock);
    *out = cur;
    pthread_mutex_unlock(&lock);
}

int conf_set(const conf_t *c) {
    pthread_mutex_lock(&lock);
    cur = *c;
    int rc = -1;
    char tmp[sizeof file + 4];
    snprintf(tmp, sizeof tmp, "%s.new", file);
    FILE *f = fopen(tmp, "w");
    if (f) {
        chmod(tmp, 0600);
        int ok = fprintf(f, "server=%s\nhttp_server=%s\nkey=%s\nhost_ip=%s\npin=%s\ntls_verify=%d\nopen_browser=%d\nlines=%d\nremote=%d\n",
                         c->server, c->http_server, c->key, c->host_ip, c->pin, c->tls_verify, c->open_browser, c->lines, c->remote) > 0;
        if (fclose(f) == 0 && ok && rename(tmp, file) == 0) rc = 0;
    }
    pthread_mutex_unlock(&lock);
    return rc;
}
