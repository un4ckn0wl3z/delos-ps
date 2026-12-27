/* A small HTTP client over TCP or TLS (mbedTLS). It asks in HTTP/1.0 so a reply
 * is never chunked: the body is Content-Length bytes, or runs to the close. */
#include "app.h"

#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <netdb.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <poll.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <unistd.h>

#include <mbedtls/error.h>
#include <mbedtls/sha256.h>
#include <mbedtls/ssl.h>
#include <mbedtls/x509_crt.h>

#define HEAD_CAP     (16 * 1024)
#define CONNECT_MS   10000
#define IO_TIMEOUT_S 30

struct client {
    int fd;
    int tls;
    mbedtls_ssl_context ssl;
    int64_t left; /* body bytes to go, -1 = until close */
    size_t pos, len;
    int keep;
    char host[256], port[8];
    char buf[HEAD_CAP];
};

static mbedtls_x509_crt   roots;
static mbedtls_ssl_config cfg_verify, cfg_open;

static int rng(void *ctx, unsigned char *out, size_t n) {
    (void)ctx;
    sys_random(out, n);
    return 0;
}

static int make_cfg(mbedtls_ssl_config *c, int verify) {
    mbedtls_ssl_config_init(c);
    int rc = mbedtls_ssl_config_defaults(c, MBEDTLS_SSL_IS_CLIENT, MBEDTLS_SSL_TRANSPORT_STREAM,
                                         MBEDTLS_SSL_PRESET_DEFAULT);
    if (rc) return rc;
    mbedtls_ssl_conf_rng(c, rng, NULL);
    mbedtls_ssl_conf_ca_chain(c, &roots, NULL);
    mbedtls_ssl_conf_authmode(c, verify ? MBEDTLS_SSL_VERIFY_REQUIRED : MBEDTLS_SSL_VERIFY_NONE);
    return 0;
}

int client_global_init(void) {
    mbedtls_x509_crt_init(&roots);
    int rc = mbedtls_x509_crt_parse(&roots, (const unsigned char *)ca_start, (size_t)(ca_end - ca_start));
    if (rc) app_log("tls: %d root certificates not read (rc=%d)", rc > 0 ? rc : -1, rc);
    if (rc < 0) return rc;
    rc = make_cfg(&cfg_verify, 1);
    return rc ? rc : make_cfg(&cfg_open, 0);
}

static int io_send(void *ctx, const unsigned char *b, size_t n) {
    ssize_t r = send(*(int *)ctx, b, n, MSG_NOSIGNAL);
    if (r >= 0) return (int)r;
    return errno == EINTR ? MBEDTLS_ERR_SSL_WANT_WRITE : MBEDTLS_ERR_SSL_CONN_EOF;
}

static int io_recv(void *ctx, unsigned char *b, size_t n) {
    ssize_t r = recv(*(int *)ctx, b, n, 0);
    if (r >= 0) return (int)r;
    return errno == EINTR ? MBEDTLS_ERR_SSL_WANT_READ
         : (errno == EAGAIN || errno == EWOULDBLOCK) ? MBEDTLS_ERR_SSL_TIMEOUT : MBEDTLS_ERR_SSL_CONN_EOF;
}

static int raw_write(client_t *c, const char *b, size_t n) {
    while (n) {
        int r = c->tls ? mbedtls_ssl_write(&c->ssl, (const unsigned char *)b, n)
                       : io_send(&c->fd, (const unsigned char *)b, n);
        if (r == MBEDTLS_ERR_SSL_WANT_READ || r == MBEDTLS_ERR_SSL_WANT_WRITE) continue;
        if (r <= 0) return -1;
        b += r;
        n -= (size_t)r;
    }
    return 0;
}

static int raw_read(client_t *c, void *b, size_t n) {
    for (;;) {
        int r = c->tls ? mbedtls_ssl_read(&c->ssl, b, n) : io_recv(&c->fd, b, n);
        if (r == MBEDTLS_ERR_SSL_WANT_READ || r == MBEDTLS_ERR_SSL_WANT_WRITE) continue;
        if (r == MBEDTLS_ERR_SSL_PEER_CLOSE_NOTIFY) return 0;
        return r < 0 ? -1 : r;
    }
}

static int dial_addr(const struct sockaddr *sa, socklen_t len) {
    int fd = socket(sa->sa_family, SOCK_STREAM, 0);
    if (fd < 0) return -1;
    /* A seedbox is often 200 ms away, and one connection carries at most a buffer per round
     * trip: 64 KB would be 0.3 MB/s. Asked for before connecting, as the window scale is fixed then. */
    static int told;
    int have = 0;
    socklen_t hl = sizeof have;
    getsockopt(fd, SOL_SOCKET, SO_RCVBUF, &have, &hl);
    for (int want = 8 << 20; want > have; want /= 2)
        if (setsockopt(fd, SOL_SOCKET, SO_RCVBUF, &want, sizeof want) == 0) break;
    if (!told) {
        int now = 0;
        hl = sizeof now;
        getsockopt(fd, SOL_SOCKET, SO_RCVBUF, &now, &hl);
        app_log("net: receive buffer %d KB (was %d)", now / 1024, have / 1024);
        told = 1;
    }
    int fl = fcntl(fd, F_GETFL, 0);
    fcntl(fd, F_SETFL, fl | O_NONBLOCK);
    if (connect(fd, sa, len) != 0) {
        struct pollfd p = { .fd = fd, .events = POLLOUT };
        int e = 0;
        socklen_t el = sizeof e;
        if (errno != EINPROGRESS || poll(&p, 1, CONNECT_MS) != 1 ||
            getsockopt(fd, SOL_SOCKET, SO_ERROR, &e, &el) != 0 || e != 0) {
            close(fd);
            return -1;
        }
    }
    fcntl(fd, F_SETFL, fl & ~O_NONBLOCK);
    struct timeval tv = { .tv_sec = IO_TIMEOUT_S };
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof tv);
    setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof tv);
    int one = 1;
    setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, &one, sizeof one);
    return fd;
}

static int dial(const char *host, const char *port, const char *ip, char *err, size_t cap) {
    struct sockaddr_in sa;
    memset(&sa, 0, sizeof sa);
    sa.sin_family = AF_INET;
    sa.sin_port = htons((uint16_t)atoi(port));
    if (inet_pton(AF_INET, *ip ? ip : host, &sa.sin_addr) == 1) {
        int fd = dial_addr((struct sockaddr *)&sa, sizeof sa);
        if (fd < 0) snprintf(err, cap, "cannot connect to %s:%s", *ip ? ip : host, port);
        return fd;
    }
    struct addrinfo hints, *list = NULL;
    memset(&hints, 0, sizeof hints);
    hints.ai_family = AF_INET; /* the console's own network is IPv4 first */
    hints.ai_socktype = SOCK_STREAM;
    if (getaddrinfo(host, port, &hints, &list) != 0 || !list) {
        snprintf(err, cap, "DNS found no address for %s (is the console's DNS blocking it? try host_ip)", host);
        return -1;
    }
    int fd = -1;
    for (struct addrinfo *a = list; a && fd < 0; a = a->ai_next) fd = dial_addr(a->ai_addr, a->ai_addrlen);
    freeaddrinfo(list);
    if (fd < 0) snprintf(err, cap, "cannot connect to %s:%s", host, port);
    return fd;
}

static int split_base(const char *base, int *tls, char *host, size_t hcap, char *port, size_t pcap) {
    const char *p;
    if (!strncmp(base, "https://", 8)) { *tls = 1; p = base + 8; }
    else if (!strncmp(base, "http://", 7)) { *tls = 0; p = base + 7; }
    else return -1;
    size_t n = strcspn(p, ":/");
    if (n == 0 || n >= hcap) return -1;
    memcpy(host, p, n);
    host[n] = 0;
    p += n;
    snprintf(port, pcap, "%s", *tls ? "443" : "80");
    if (*p == ':') {
        n = strspn(++p, "0123456789");
        if (n == 0 || n >= pcap) return -1;
        memcpy(port, p, n);
        port[n] = 0;
        p += n;
    }
    return *p ? -1 : 0; /* no path in the base */
}

static void head_value(const char *line, const char *name, char *out, size_t cap) {
    size_t n = strlen(name);
    if (strncasecmp(line, name, n) != 0 || line[n] != ':') return;
    line += n + 1;
    while (*line == ' ' || *line == '\t') line++;
    snprintf(out, cap, "%s", line);
}

static int read_head(client_t *c, reply_t *r) {
    char *end;
    c->len = 0;
    for (;;) {
        if (c->len + 1 >= sizeof c->buf) return -1;
        int n = raw_read(c, c->buf + c->len, sizeof c->buf - 1 - c->len);
        if (n <= 0) return -1;
        c->len += (size_t)n;
        c->buf[c->len] = 0;
        if ((end = strstr(c->buf, "\r\n\r\n"))) break;
    }
    *end = 0;
    c->pos = (size_t)(end + 4 - c->buf);
    if (sscanf(c->buf, "HTTP/%*d.%*d %d", &r->status) != 1) return -1;
    char len[32] = "", keep[32] = "";
    for (char *line = strstr(c->buf, "\r\n"); line; ) {
        line += 2;
        char *next = strstr(line, "\r\n");
        if (next) *next = 0;
        head_value(line, "Content-Length", len, sizeof len);
        head_value(line, "Content-Range", r->range, sizeof r->range);
        head_value(line, "Connection", keep, sizeof keep);
        head_value(line, "Content-Type", r->type, sizeof r->type);
        head_value(line, "Last-Modified", r->modified, sizeof r->modified);
        line = next;
    }
    r->length = *len ? strtoll(len, NULL, 10) : -1;
    r->keep = c->keep = !strcasecmp(keep, "keep-alive");
    return 0;
}

static int request(client_t *c, const char *method, const char *path, const char *headers, const char *body, reply_t *r, char *err, size_t cap) {
    char req[4096];
    size_t blen = body ? strlen(body) : 0;
    int n = snprintf(req, sizeof req, "%s %s HTTP/1.0\r\nHost: %s:%s\r\nUser-Agent: delos-ps/" APP_VERSION "\r\n%s", method, path,
                     c->host, c->port, headers ? headers : "");
    if (body && n > 0 && (size_t)n < sizeof req)
        n += snprintf(req + n, sizeof req - (size_t)n,
                      "Content-Type: application/x-www-form-urlencoded\r\nContent-Length: %zu\r\n", blen);
    if (n > 0 && (size_t)n < sizeof req) n += snprintf(req + n, sizeof req - (size_t)n, "\r\n");
    if (n <= 0 || (size_t)n >= sizeof req) {
        snprintf(err, cap, "request too long");
        return -1;
    }
    if (raw_write(c, req, (size_t)n) || (blen && raw_write(c, body, blen)) || read_head(c, r)) {
        snprintf(err, cap, "%s closed the connection without an answer", c->host);
        return -1;
    }
    c->left = !strcmp(method, "HEAD") ? 0 : r->length;
    return 0;
}

client_t *client_open(const char *method, const char *base, const char *path,
                      const char *headers, const char *body, const conf_t *conf,
                      reply_t *r, char *err, size_t cap) {
    char host[256], port[8];
    memset(r, 0, sizeof *r);
    r->length = -1;
    int tls;
    if (split_base(base, &tls, host, sizeof host, port, sizeof port) != 0) {
        snprintf(err, cap, "the server address is empty or not like https://host:port");
        return NULL;
    }
    client_t *c = calloc(1, sizeof *c);
    if (!c) { snprintf(err, cap, "out of memory"); return NULL; }
    c->fd = dial(host, port, conf->host_ip, err, cap);
    if (c->fd < 0) { free(c); return NULL; }
    if (tls) {
        c->tls = 1;
        mbedtls_ssl_init(&c->ssl);
        int rc = mbedtls_ssl_setup(&c->ssl, conf->tls_verify ? &cfg_verify : &cfg_open);
        if (!rc) rc = mbedtls_ssl_set_hostname(&c->ssl, host);
        if (!rc) {
            mbedtls_ssl_set_bio(&c->ssl, &c->fd, io_send, io_recv, NULL);
            do rc = mbedtls_ssl_handshake(&c->ssl);
            while (rc == MBEDTLS_ERR_SSL_WANT_READ || rc == MBEDTLS_ERR_SSL_WANT_WRITE);
        }
        if (rc) {
            uint32_t v = mbedtls_ssl_get_verify_result(&c->ssl);
            const char *why = rc != MBEDTLS_ERR_X509_CERT_VERIFY_FAILED ? "handshake failed"
                : v & MBEDTLS_X509_BADCERT_EXPIRED ? "certificate expired (or the console's clock is wrong)"
                : v & MBEDTLS_X509_BADCERT_FUTURE ? "certificate not valid yet (is the console's clock wrong?)"
                : v & MBEDTLS_X509_BADCERT_CN_MISMATCH ? "certificate is for another name"
                : "certificate not trusted. If the server made it itself, turn off the certificate check and pair";
            snprintf(err, cap, "TLS to %s: %s (-0x%x)", host, why, (unsigned)-rc);
            client_close(c);
            return NULL;
        }
        const mbedtls_x509_crt *crt = mbedtls_ssl_get_peer_cert(&c->ssl);
        unsigned char sum[32];
        if (crt && mbedtls_sha256(crt->pk_raw.p, crt->pk_raw.len, sum, 0) == 0)
            for (int i = 0; i < 32; i++) snprintf(r->cert + i * 2, 3, "%02x", sum[i]);
        if (!conf->tls_verify && *conf->pin && strcmp(conf->pin, r->cert) != 0) {
            snprintf(err, cap, "this is not the server from when you paired. If you changed the server, pair again");
            client_close(c);
            return NULL;
        }
    }
    snprintf(c->host, sizeof c->host, "%s", host);
    snprintf(c->port, sizeof c->port, "%s", port);
    if (request(c, method, path, headers, body, r, err, cap) != 0) {
        client_close(c);
        return NULL;
    }
    return c;
}

int client_reusable(const client_t *c) { return c->keep && c->left == 0 && c->pos >= c->len; }

int client_again(client_t *c, const char *method, const char *path, const char *headers, reply_t *r) {
    char err[256];
    memset(r, 0, sizeof *r);
    r->length = -1;
    c->pos = c->len = 0;
    return request(c, method, path, headers, NULL, r, err, sizeof err);
}

void client_abort(client_t *c) { shutdown(c->fd, SHUT_RDWR); }

int client_read(client_t *c, void *buf, size_t n) {
    if (c->left == 0) return 0;
    if (c->left > 0 && (int64_t)n > c->left) n = (size_t)c->left;
    int r;
    if (c->pos < c->len) {
        size_t have = c->len - c->pos;
        if (n > have) n = have;
        memcpy(buf, c->buf + c->pos, n);
        c->pos += n;
        r = (int)n;
    } else {
        r = raw_read(c, buf, n);
        if (r == 0 && c->left > 0) return -1; /* cut short */
    }
    if (r > 0 && c->left > 0) c->left -= r;
    return r;
}

void client_close(client_t *c) {
    if (!c) return;
    if (c->tls) {
        mbedtls_ssl_close_notify(&c->ssl);
        mbedtls_ssl_free(&c->ssl);
    }
    close(c->fd);
    free(c);
}
