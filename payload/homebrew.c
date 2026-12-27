/* Homebrew that isn't a package: ELF payloads and app folders. */
#include "app.h"

#include <arpa/inet.h>
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

#define MAX_ELF      (64ll << 20)
#define MAX_LIST     (12ll << 20)
#define MAX_RESUMES  20
#define PATH_CAP     512

/* The whole of a small reply. NULL with the reason in err. */
static char *fetch(const char *base, const char *path, const conf_t *c, long long max, size_t *len, char *err, size_t cap) {
    reply_t r;
    client_t *up = client_open("GET", base, path, NULL, NULL, c, &r, err, cap);
    if (!up) return NULL;
    char *b = NULL;
    size_t n = 0, room = r.length >= 0 ? (size_t)r.length + 1 : 256 * 1024;
    int k = -1;
    if (r.status != 200) snprintf(err, cap, "server: HTTP %d", r.status);
    else if (r.length > max) snprintf(err, cap, "too large");
    else if ((b = malloc(room))) {
        while ((k = client_read(up, b + n, room - n)) > 0) {
            n += (size_t)k;
            if (n < room) continue;
            char *nb = (long long)room < max ? realloc(b, room *= 2) : NULL;
            if (!nb) { k = -1; break; }
            b = nb;
        }
        if (k < 0) snprintf(err, cap, "the download was cut short");
    } else snprintf(err, cap, "out of memory");
    client_close(up);
    if (k < 0) { free(b); return NULL; }
    b[n] = 0;
    *len = n;
    return b;
}

/* ---------- payloads ---------- */

/* What the loader and the new payload print goes to our log for a while. */
static void *listen_to(void *arg) {
    int fd = (int)(intptr_t)arg;
    char buf[512];
    time_t end = time(NULL) + 15;
    size_t n = 0;
    for (;;) {
        ssize_t r = time(NULL) < end ? recv(fd, buf + n, sizeof buf - 1 - n, 0) : 0;
        if (r < 0 && (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR)) continue;
        if (r > 0) n += (size_t)r;
        buf[n] = 0;
        char *s = buf, *nl;
        while ((nl = strpbrk(s, "\r\n"))) {
            *nl = 0;
            if (*s) app_log("run> %s", s);
            s = nl + 1;
        }
        n -= (size_t)(s - buf);
        memmove(buf, s, n);
        if (r <= 0 || n >= sizeof buf - 1) {
            if (n) { buf[n] = 0; app_log("run> %s", buf); n = 0; }
            if (r <= 0) break;
        }
    }
    close(fd);
    return NULL;
}

int elf_send(const char *base, const char *path, const conf_t *c, char *err, size_t cap) {
    size_t n;
    char *b = fetch(base, path, c, MAX_ELF, &n, err, cap);
    if (!b) return -1;
    static const char *const magic[] = { "\177ELF", "\x4f\x15\x3d\x1d", "\x54\x14\xf5\xee" };
    int ok = 0;
    for (int i = 0; i < 3; i++) ok |= n >= 64 && !memcmp(b, magic[i], 4);
    if (!ok) { snprintf(err, cap, "not an ELF payload"); free(b); return -1; }

    int fd = socket(AF_INET, SOCK_STREAM, 0);
    struct sockaddr_in a;
    memset(&a, 0, sizeof a);
    a.sin_family = AF_INET;
    a.sin_port = htons((uint16_t)sys_elf_port());
    a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    struct timeval tv = { .tv_sec = 20 };
    if (fd >= 0) setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof tv);
    if (fd < 0 || connect(fd, (struct sockaddr *)&a, sizeof a) != 0) {
        snprintf(err, cap, "no ELF loader answers on port %d", sys_elf_port());
        if (fd >= 0) close(fd);
        free(b);
        return -1;
    }
    size_t at = 0;
    while (at < n) {
        ssize_t r = send(fd, b + at, n - at, MSG_NOSIGNAL);
        if (r < 0 && errno == EINTR) continue;
        if (r <= 0) break;
        at += (size_t)r;
    }
    free(b);
    if (at < n) {
        snprintf(err, cap, "the ELF loader stopped taking the file");
        close(fd);
        return -1;
    }
    shutdown(fd, SHUT_WR);
    tv.tv_sec = 2;
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof tv);
    pthread_t t;
    if (pthread_create(&t, NULL, listen_to, (void *)(intptr_t)fd) == 0) pthread_detach(t);
    else close(fd);
    return 0;
}

/* ---------- app folders and ROMs ---------- */

#define MAX_QUEUE 200

/* One thing to copy: every file on the server's list, into dir. */
typedef struct {
    conf_t conf;
    char   path[URL_CAP]; /* /dl/<token>/files */
    char   dir[PATH_CAP];
    char   name[160];
    int    replace;       /* may files of the same name that differ be replaced? */
} job_t;

static struct {
    pthread_mutex_t lock;
    job_t          *queue[MAX_QUEUE];
    int             queued, busy, files, file, finished;
    long long       total, done;
    char            name[160], dir[PATH_CAP], error[256], last[160], last_dir[PATH_CAP];
} job = { .lock = PTHREAD_MUTEX_INITIALIZER };
static atomic_int stop;

static void note(long long add, int file) {
    pthread_mutex_lock(&job.lock);
    job.done += add;
    job.file += file;
    pthread_mutex_unlock(&job.lock);
}

/* Relative, no "..", nothing odd: the list comes over the network. */
int path_ok(const char *p) {
    if (!*p || strlen(p) >= PATH_CAP) return 0;
    for (const char *s = p;; ) {
        size_t n = strcspn(s, "/");
        if (n == 0 || (n == 1 && s[0] == '.') || (n == 2 && s[0] == '.' && s[1] == '.') || n > 250) return 0;
        for (size_t i = 0; i < n; i++)
            if ((unsigned char)s[i] < 32 || s[i] == 127 || s[i] == '\\') return 0;
        if (!s[n]) return 1;
        s += n + 1;
    }
}

static void url_encode(char *out, const char *s) {
    static const char hex[] = "0123456789ABCDEF";
    for (; *s; s++) {
        unsigned char c = (unsigned char)*s;
        if ((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' || c == '.' || c == '_') *out++ = (char)c;
        else { *out++ = '%'; *out++ = hex[c >> 4]; *out++ = hex[c & 15]; }
    }
    *out = 0;
}

/* Makes the folders on the way to full, from byte `from` on. */
static int make_parents(char *full, size_t from) {
    for (char *p = full + from; (p = strchr(p, '/')); p++) {
        *p = 0;
        int rc = mkdir(full, 0755);
        int e = errno;
        *p = '/';
        if (rc != 0 && e != EEXIST) return -1;
    }
    return 0;
}

/* One file, by way of a .part beside it, so a running app never sees half of one. */
static int get_file(const job_t *J, const char *dl, const char *rel, const char *full, long long size, long long mtime, char *buf, size_t bufcap,
                    char *err, size_t cap) {
    char part[PATH_CAP * 2 + 16], url[URL_CAP + PATH_CAP * 3 + 16], range[64];
    snprintf(part, sizeof part, "%s.part", full);
    int n = snprintf(url, sizeof url, "%s/file?p=", dl);
    url_encode(url + n, rel);
    int fd = open(part, O_WRONLY | O_CREAT | O_TRUNC, 0755);
    if (fd < 0) { snprintf(err, cap, "cannot write %.150s: %s", rel, strerror(errno)); return -1; }
    long long at = 0;
    int tries = 0, rc = -1;
    while (!atomic_load(&stop)) {
        if (at == size) { rc = 0; break; }
        if (tries) sleep(tries < 5 ? 1 : 5);
        snprintf(range, sizeof range, "Range: bytes=%lld-\r\n", at);
        reply_t r;
        client_t *up = client_open("GET", J->conf.server, url, at ? range : NULL, NULL, &J->conf, &r, err, cap);
        if (up && (r.status != (at ? 206 : 200) || r.length != size - at)) {
            snprintf(err, cap, "%.150s changed on the server (HTTP %d), start again", rel, r.status);
            client_close(up);
            break;
        }
        int k = -1, wfail = 0;
        while (up && !atomic_load(&stop) && (k = client_read(up, buf, bufcap)) > 0) {
            for (ssize_t w, o = 0; o < k; o += w)
                if ((w = write(fd, buf + o, (size_t)(k - o))) <= 0) { wfail = 1; break; }
            if (wfail) break;
            at += k;
            note(k, 0);
            tries = 0;
        }
        client_close(up);
        if (wfail) { snprintf(err, cap, "cannot write %.150s: %s", rel, strerror(errno)); break; }
        if (at < size && ++tries > MAX_RESUMES) {
            if (!*err) snprintf(err, cap, "the connection keeps dropping");
            break;
        }
    }
    if (close(fd) != 0) rc = -1;
    struct timeval tv[2] = { { .tv_sec = (time_t)mtime }, { .tv_sec = (time_t)mtime } };
    if (rc == 0 && (utimes(part, tv) != 0 || rename(part, full) != 0)) {
        snprintf(err, cap, "cannot write %.150s: %s", rel, strerror(errno));
        rc = -1;
    }
    if (rc != 0) unlink(part);
    return rc;
}

/* USB drives keep times to two seconds. */
static int same_file(const struct stat *st, long long size, long long mtime) {
    long long d = (long long)st->st_mtime - mtime;
    return st->st_size == size && d >= -2 && d <= 2;
}

static void copy_one(const job_t *J, char err[256]) {
    char full[PATH_CAP * 2 + 8], dl[URL_CAP], list_path[URL_CAP + 16];
    snprintf(list_path, sizeof list_path, "%s", J->path);
    snprintf(dl, sizeof dl, "%s", J->path);
    *strrchr(dl, '/') = 0; /* /dl/<token>/files -> /dl/<token> */
    size_t len = 0, bufcap = 256 * 1024, top = strcspn(J->dir + 1, "/") + 2;
    char *buf = malloc(bufcap), *list = buf ? fetch(J->conf.server, list_path, &J->conf, MAX_LIST, &len, err, 256) : NULL;
    if (!list) goto out;

    /* First the whole list: every path good, nothing in the way, enough room. */
    long long total = 0, need = 0;
    int files = 0;
    for (char *l = list, *nl; *l; l = nl + 1) {
        long long size, mtime;
        int o = 0;
        if (!(nl = strchr(l, '\n'))) { snprintf(err, 256, "the file list was cut short"); goto out; }
        *nl = 0;
        if (sscanf(l, "%lld %lld %n", &size, &mtime, &o) != 2 || !o || size < 0 || !path_ok(l + o)) {
            snprintf(err, 256, "the server's file list has a path this payload won't write");
            goto out;
        }
        total += size;
        files++;
        struct stat st;
        snprintf(full, sizeof full, "%s/%s", J->dir, l + o);
        int there = stat(full, &st) == 0;
        if (there && !S_ISREG(st.st_mode)) { snprintf(err, 256, "%.150s is a folder there", l + o); goto out; }
        if (there && !same_file(&st, size, mtime) && !J->replace) {
            snprintf(err, 256, "another %.150s is already there", l + o);
            goto out;
        }
        if (!there || !same_file(&st, size, mtime)) need += size;
        *nl = '\n';
    }
    pthread_mutex_lock(&job.lock);
    job.total = total;
    job.files = files;
    pthread_mutex_unlock(&job.lock);
    snprintf(full, sizeof full, "%s/", J->dir);
    if (make_parents(full, top) != 0) { snprintf(err, 256, "cannot make the folder %.180s: %s", J->dir, strerror(errno)); goto out; }
    long long room = sys_free_bytes(J->dir);
    if (room >= 0 && room < need + (64ll << 20)) { snprintf(err, 256, "not enough free space"); goto out; }

    for (char *l = list, *nl; *l; l = nl + 1) {
        long long size, mtime;
        int o = 0;
        nl = strchr(l, '\n');
        *nl = 0;
        if (sscanf(l, "%lld %lld %n", &size, &mtime, &o) != 2) goto out;
        struct stat st;
        snprintf(full, sizeof full, "%s/%s", J->dir, l + o);
        if (stat(full, &st) == 0 && same_file(&st, size, mtime)) note(size, 1); /* here already */
        else {
            if (make_parents(full, strlen(J->dir) + 1) != 0) {
                snprintf(err, 256, "cannot make a folder for %.150s: %s", l + o, strerror(errno));
                goto out;
            }
            *err = 0;
            if (get_file(J, dl, l + o, full, size, mtime, buf, bufcap, err, 256) != 0) {
                if (atomic_load(&stop)) snprintf(err, 256, "stopped");
                else if (!*err) snprintf(err, 256, "cannot write %.150s", l + o);
                goto out;
            }
            *err = 0;
            note(0, 1);
        }
    }
    strcat(list_path, "?done=1");
    char ignore[256];
    free(fetch(J->conf.server, list_path, &J->conf, 1024, &len, ignore, sizeof ignore));
out:
    free(list);
    free(buf);
}

static void *copy_worker(void *arg) {
    (void)arg;
    int good = 0;
    for (;;) {
        pthread_mutex_lock(&job.lock);
        if (!job.queued) {
            job.busy = 0;
            pthread_mutex_unlock(&job.lock);
            break;
        }
        job_t *J = job.queue[0];
        memmove(job.queue, job.queue + 1, (size_t)--job.queued * sizeof *job.queue);
        job.total = job.done = job.files = job.file = 0;
        snprintf(job.name, sizeof job.name, "%s", J->name);
        snprintf(job.dir, sizeof job.dir, "%s", J->dir);
        atomic_store(&stop, 0);
        pthread_mutex_unlock(&job.lock);

        char err[256] = "";
        copy_one(J, err);
        app_log("copy: %s to %s: %s", J->name, J->dir, *err ? err : "done");
        good += !*err;
        pthread_mutex_lock(&job.lock);
        memcpy(job.error, err, sizeof job.error);
        snprintf(job.last, sizeof job.last, "%s", J->name);
        snprintf(job.last_dir, sizeof job.last_dir, "%s", J->dir);
        job.finished++;
        pthread_mutex_unlock(&job.lock);
        free(J);
    }
    if (good) {
        char msg[64];
        snprintf(msg, sizeof msg, "Delos PS: %d copied to this console", good);
        sys_notify(msg);
    }
    return NULL;
}

int copy_add(const char *path, const char *dir, const char *name, int replace, const conf_t *c, char *err, size_t cap) {
    if (!strrchr(path, '/') || strlen(dir) >= PATH_CAP) { snprintf(err, cap, "bad request"); return -1; }
    job_t *J = calloc(1, sizeof *J);
    if (!J) { snprintf(err, cap, "out of memory"); return -1; }
    J->conf = *c;
    J->replace = replace;
    snprintf(J->path, sizeof J->path, "%s", path);
    snprintf(J->dir, sizeof J->dir, "%s", dir);
    snprintf(J->name, sizeof J->name, "%s", name);
    int rc = 0;
    pthread_mutex_lock(&job.lock);
    if (job.queued == MAX_QUEUE) {
        snprintf(err, cap, "%d are waiting already", MAX_QUEUE);
        rc = -1;
    } else {
        job.queue[job.queued++] = J;
        if (!job.busy) {
            pthread_attr_t at;
            pthread_attr_init(&at);
            pthread_attr_setdetachstate(&at, PTHREAD_CREATE_DETACHED);
            pthread_attr_setstacksize(&at, 512 * 1024);
            pthread_t t;
            job.busy = 1;
            if (pthread_create(&t, &at, copy_worker, NULL) != 0) {
                job.busy = 0;
                job.queued--;
                snprintf(err, cap, "could not start");
                rc = -1;
            }
        }
    }
    pthread_mutex_unlock(&job.lock);
    if (rc) free(J);
    return rc;
}

/* Stops the one running; with all, forgets the ones waiting too. */
void copy_cancel(int all) {
    pthread_mutex_lock(&job.lock);
    while (all && job.queued) free(job.queue[--job.queued]);
    atomic_store(&stop, 1);
    pthread_mutex_unlock(&job.lock);
}

size_t copy_state(char *out, size_t cap) {
    char name[400], dir[PATH_CAP * 2], error[600], last[400], last_dir[PATH_CAP * 2];
    pthread_mutex_lock(&job.lock);
    json_str(name, sizeof name, job.name);
    json_str(dir, sizeof dir, job.dir);
    json_str(error, sizeof error, job.error);
    json_str(last, sizeof last, job.last);
    json_str(last_dir, sizeof last_dir, job.last_dir);
    int n = snprintf(out, cap,
                     "{\"busy\":%s,\"name\":\"%s\",\"dir\":\"%s\",\"total\":%lld,\"done\":%lld,\"files\":%d,\"file\":%d,"
                     "\"queued\":%d,\"finished\":%d,\"last\":\"%s\",\"last_dir\":\"%s\",\"error\":\"%s\"}",
                     job.busy ? "true" : "false", name, dir, job.total, job.done, job.files, job.file, job.queued, job.finished,
                     last, last_dir, error);
    pthread_mutex_unlock(&job.lock);
    return n < (int)cap ? (size_t)n : cap - 1;
}

/* ---------- choosing a folder ---------- */

/* An absolute path under one of the drives, with nothing odd in it, and not our own folder. */
int folder_ok(const char *p) {
    if (p[0] != '/' || !path_ok(p + 1)) return 0;
    size_t own = strlen(SYS_DATA_DIR);
    if (!strncmp(p, SYS_DATA_DIR, own) && (!p[own] || p[own] == '/')) return 0;
    for (const char *const *r = SYS_DRIVES; *r; r++) {
        size_t n = strlen(*r);
        if (!strncmp(p, *r, n) && (!p[n] || p[n] == '/')) return sys_drive_there(*r);
    }
    return 0;
}

/* Folders in p, or the drives when p is empty: {"path":..., "free":n, "folders":[...]} */
char *folder_list(const char *p, size_t *len) {
    size_t cap = 256 * 1024, n;
    char *out = malloc(cap), q[1600];
    if (!out) return NULL;
    json_str(q, sizeof q, p);
    n = (size_t)snprintf(out, cap, "{\"path\":\"%s\",\"free\":%lld,\"folders\":[", q, *p ? sys_free_bytes(p) : -1);
    int any = 0;
    if (!*p) {
        for (const char *const *r = SYS_DRIVES; *r; r++) {
            struct stat st;
            /* An empty mount point is a drive that isn't plugged in: it is on its parent's device. */
            if (stat(*r, &st) != 0 || !S_ISDIR(st.st_mode) || !sys_drive_there(*r)) continue;
            n += (size_t)snprintf(out + n, cap - n, "%s\"%s\"", any++ ? "," : "", *r);
        }
    } else {
        DIR *d = opendir(p);
        struct dirent *e;
        while (d && (e = readdir(d)) && n + 1700 < cap) {
            char full[PATH_CAP * 2];
            struct stat st;
            if (e->d_name[0] == '.' || (size_t)snprintf(full, sizeof full, "%s/%s", p, e->d_name) >= PATH_CAP || !folder_ok(full) ||
                stat(full, &st) != 0 || !S_ISDIR(st.st_mode)) continue;
            json_str(q, sizeof q, e->d_name);
            n += (size_t)snprintf(out + n, cap - n, "%s\"%s\"", any++ ? "," : "", q);
        }
        if (d) closedir(d);
    }
    n += (size_t)snprintf(out + n, cap - n, "]}");
    *len = n;
    return out;
}
