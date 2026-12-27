/* Everything that is only true on the console. */
#include "app.h"

#include <fcntl.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/param.h>
#include <sys/mount.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <unistd.h>

#include <ps5/kernel.h>

const char *const SYS_DATA_DIR = "/data/delos-ps";
const char *const SYS_HOMEBREW_DIR = "/data/homebrew";
const char *const SYS_DRIVES[] = { "/data", "/mnt/usb0", "/mnt/usb1", "/mnt/usb2", "/mnt/usb3", "/mnt/usb4", "/mnt/usb5",
                                   "/mnt/usb6", "/mnt/usb7", "/mnt/ext0", "/mnt/ext1", NULL };

const char *const SYS_APP_DIRS[] = { "/user/app", "/mnt/ext0/user/app", "/mnt/ext1/user/app", NULL };
const char *const SYS_META_DIRS[] = { "/system_data/priv/appmeta", "/system_data/priv/appmeta/external", "/user/appmeta", "/user/appmeta/external", NULL };
const int SYS_IS_HOST = 0;
const char *const SYS_GAMES_DIR = "/user";

/* A drive that isn't plugged in leaves an empty folder on the device above it. */
int sys_drive_there(const char *path) {
    char up[64];
    struct stat a, b;
    snprintf(up, sizeof up, "%s/..", path);
    return !strncmp(path, "/data", 5) || (stat(path, &a) == 0 && stat(up, &b) == 0 && a.st_dev != b.st_dev);
}

int sys_elf_port(void) { return 9021; }

long long sys_free_bytes(const char *path) {
    struct statfs st;
    return statfs(path, &st) == 0 ? (long long)st.f_bavail * (long long)st.f_bsize : -1;
}

/* The system service identity the install library asks for. */
#define AUTHID_SYSTEM 0x4801000000000013ull

typedef struct {
    char reserved[45];
    char message[3075];
} notify_t;

/* The tail matters: the system reads past the six known pointers, and leftovers
 * there make it refuse a good package. Found out by ps5upload. */
typedef struct {
    const char *uri, *ex_uri, *playgo_scenario_id, *content_id, *content_name, *icon_url;
    uint64_t    tail[8];
} meta_t;

typedef struct {
    char content_id[48];
    int  type, platform;
} pkg_info_t;

typedef struct {
    char          languages[30][8];
    char          scenario_ids[64][3];
    char          content_ids[64][48];
    unsigned char unknown[6480];
} playgo_t;

int sceKernelSendNotificationRequest(int, notify_t *, size_t, int);
int sceUserServiceInitialize(void *);
int sceSystemServiceLaunchWebBrowser(const char *, void *);
int sceAppInstUtilInitialize(void);
int sceAppInstUtilInstallByPackage(meta_t *, pkg_info_t *, playgo_t *);
int sceNetCtlInit(void);
int sceNetCtlGetInfo(int, void *);

/* Only this process: root, the real file system, the install service's identity.
 * Most loaders have done it already; the kernel itself is not patched. */
void sys_boot(void) {
    pid_t pid = getpid();
    uint64_t had = kernel_get_ucred_authid(pid);
    int uid = getuid(), rc = 0;
    if (uid != 0) {
        rc |= kernel_set_ucred_uid(pid, 0);
        rc |= kernel_set_ucred_ruid(pid, 0);
        rc |= kernel_set_ucred_svuid(pid, 0);
    }
    if (access("/user/app", F_OK) != 0) {
        intptr_t root = kernel_get_root_vnode();
        if (root) {
            rc |= kernel_set_proc_rootdir(pid, root);
            rc |= kernel_set_proc_jaildir(pid, 0);
        }
    }
    if (had != AUTHID_SYSTEM) rc |= kernel_set_ucred_authid(pid, AUTHID_SYSTEM);
    uint8_t caps[16];
    memset(caps, 0xff, sizeof caps);
    rc |= kernel_set_ucred_caps(pid, caps);
    app_log("boot: fw=%08x uid=%d authid=%016llx files=%s rc=%d", kernel_get_fw_version(), uid,
            (unsigned long long)had, access("/user/app", F_OK) == 0 ? "ok" : "NO", rc);
}

void sys_notify(const char *text) {
    static notify_t r;
    memset(&r, 0, sizeof r);
    snprintf(r.message, sizeof r.message, "%s", text);
    sceKernelSendNotificationRequest(0, &r, sizeof r, 0);
}

void sys_open_browser(const char *url) {
    sceUserServiceInitialize(0);
    int rc = sceSystemServiceLaunchWebBrowser(url, 0);
    if (rc) app_log("browser: 0x%08x", (unsigned)rc);
}

int sys_lan_ip(char *out, size_t cap) {
    char info[512];
    memset(info, 0, sizeof info);
    sceNetCtlInit(); /* an error means it is up already */
    if (sceNetCtlGetInfo(14 /* IP address */, info) != 0 || !info[0]) return -1;
    info[sizeof info - 1] = 0;
    snprintf(out, cap, "%s", info);
    return 0;
}

int sys_install_init(void) { return sceAppInstUtilInitialize(); }

int sys_install(const char *url, const char *name) {
    static meta_t     m; /* static and zeroed: see meta_t */
    static pkg_info_t p;
    static playgo_t   g;
    memset(&m, 0, sizeof m);
    memset(&p, 0, sizeof p);
    memset(&g, 0, sizeof g);
    m.uri = url;
    m.ex_uri = m.playgo_scenario_id = m.content_id = m.icon_url = "";
    m.content_name = name;
    return sceAppInstUtilInstallByPackage(&m, &p, &g);
}

void sys_random(void *p, size_t n) {
    static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
    pthread_mutex_lock(&lock);
    static int fd = -1;
    if (fd < 0) fd = open("/dev/urandom", O_RDONLY);
    size_t got = 0;
    while (fd >= 0 && got < n) {
        ssize_t r = read(fd, (char *)p + got, n - got);
        if (r <= 0) break;
        got += (size_t)r;
    }
    if (got < n) arc4random_buf((char *)p + got, n - got);
    pthread_mutex_unlock(&lock);
}
