/* The games on the console and their versions, read from the files the system keeps about
 * them: param.json for PS5 games, param.sfo for PS4 ones. */
#include "app.h"

#include <dirent.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>

#define MAX_TITLES 4000

static int title_id(const char *s) {
    for (int i = 0; i < 9; i++)
        if (i < 4 ? s[i] < 'A' || s[i] > 'Z' : s[i] < '0' || s[i] > '9') return 0;
    return !s[9];
}

static char *slurp(const char *path, size_t *n) {
    struct stat st;
    FILE *f = stat(path, &st) == 0 && S_ISREG(st.st_mode) && st.st_size > 0 && st.st_size <= 1 << 20 ? fopen(path, "rb") : NULL;
    if (!f) return NULL;
    char *b = malloc((size_t)st.st_size + 1);
    *n = b ? fread(b, 1, (size_t)st.st_size, f) : 0;
    fclose(f);
    if (b) b[*n] = 0;
    return b;
}

/* Digits and dots only: it goes to the server and into the page. */
static void take_version(char out[17], const char *v, size_t n) {
    size_t o = 0;
    for (; n && *v && o < 16 && ((*v >= '0' && *v <= '9') || *v == '.'); v++, n--) out[o++] = *v;
    out[o] = 0;
}

void version_json(const char *b, char out[17]) {
    *out = 0;
    const char *k = strstr(b, "\"contentVersion\"");
    if (!k) return;
    k += 16;
    k += strspn(k, " \t\r\n:");
    if (*k == '"') take_version(out, k + 1, 16);
}

static uint32_t le(const unsigned char *p, int n) {
    uint32_t v = 0;
    while (n--) v = v << 8 | p[n];
    return v;
}

void version_sfo(const char *buf, size_t size, char out[17]) {
    const unsigned char *b = (const unsigned char *)buf;
    *out = 0;
    if (size < 20 || memcmp(b, "\0PSF", 4) != 0) return;
    size_t keys = le(b + 8, 4), data = le(b + 12, 4), n = le(b + 16, 4);
    for (size_t i = 0; i < n && i < 1000 && 20 + (i + 1) * 16 <= size; i++) {
        const unsigned char *e = b + 20 + i * 16;
        size_t k = keys + le(e, 2), len = le(e + 4, 4), d = data + le(e + 12, 4);
        if (k + 8 > size || d > size || len > size - d) continue;
        int app = !memcmp(b + k, "APP_VER", 8);
        if (app || (!*out && !memcmp(b + k, "VERSION", 8))) take_version(out, buf + d, len);
        if (app && *out) return;
    }
}

static void version_of(const char *id, char out[17]) {
    char p[256];
    *out = 0;
    for (int i = 0; SYS_META_DIRS[i] && !*out; i++) {
        size_t n;
        snprintf(p, sizeof p, "%s/%s/param.json", SYS_META_DIRS[i], id);
        char *b = slurp(p, &n);
        if (b) version_json(b, out);
        free(b);
        if (*out) break;
        snprintf(p, sizeof p, "%s/%s/param.sfo", SYS_META_DIRS[i], id);
        b = slurp(p, &n);
        if (b) version_sfo(b, n, out);
        free(b);
    }
}

typedef struct { char id[10], version[17]; } title_t;
static title_t        *list;
static int             count;
static time_t          read_at;
static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;

static void refresh(int max_age) {
    time_t now = time(NULL);
    if (list && now >= read_at && now - read_at < max_age) return;
    title_t *l = calloc(MAX_TITLES, sizeof *l);
    int n = 0;
    if (!l) return;
    for (int i = 0; SYS_APP_DIRS[i]; i++) {
        DIR *d = opendir(SYS_APP_DIRS[i]);
        for (struct dirent *e; d && (e = readdir(d)) && n < MAX_TITLES; ) {
            char p[256];
            struct stat st;
            if (!title_id(e->d_name)) continue;
            snprintf(p, sizeof p, "%s/%.9s/app.pkg", SYS_APP_DIRS[i], e->d_name);
            if (stat(p, &st) != 0) continue; /* a folder an uninstall left behind */
            int dup = 0;
            for (int j = 0; j < n && !dup; j++) dup = !strcmp(l[j].id, e->d_name);
            if (dup) continue;
            memcpy(l[n].id, e->d_name, 10);
            version_of(l[n].id, l[n].version);
            n++;
        }
        if (d) closedir(d);
    }
    free(list);
    list = l;
    count = n;
    read_at = now;
}

/* "ID:version,ID:version", as the server takes it. Free it. */
char *titles_text(int max_age) {
    pthread_mutex_lock(&lock);
    refresh(max_age);
    char *out = malloc((size_t)count * 28 + 1);
    size_t o = 0;
    if (out) *out = 0;
    for (int i = 0; out && i < count; i++) o += (size_t)sprintf(out + o, "%s%s:%s", i ? "," : "", list[i].id, list[i].version);
    pthread_mutex_unlock(&lock);
    return out;
}
