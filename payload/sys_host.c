/* Stands in for the console on Linux, to test everything but the system calls.
 * "Installing" downloads the URL in ranges with curl, as the console does. */
#include "app.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/random.h>
#include <sys/vfs.h>
#include <unistd.h>

const char *const SYS_DATA_DIR = "/tmp/delos-ps-host";
const char *const SYS_HOMEBREW_DIR = "/tmp/delos-ps-data/homebrew";
const char *const SYS_DRIVES[] = { "/tmp/delos-ps-data", "/tmp/delos-ps-usb", NULL };
const char *const SYS_APP_DIRS[] = { "/tmp/delos-ps-data/app", NULL };
const char *const SYS_META_DIRS[] = { "/tmp/delos-ps-data/appmeta", NULL };
const int SYS_IS_HOST = 1;
const char *const SYS_GAMES_DIR = "/tmp";
int sys_drive_there(const char *path) { (void)path; return 1; }

int sys_elf_port(void) { return getenv("ELF_PORT") ? atoi(getenv("ELF_PORT")) : 9021; }
long long sys_free_bytes(const char *path) {
    struct statfs st;
    return statfs(path, &st) == 0 ? (long long)st.f_bavail * (long long)st.f_bsize : -1;
}

void sys_boot(void) { app_log("boot: host build"); }
void sys_notify(const char *t) { app_log("notify: %s", t); }
void sys_open_browser(const char *u) { app_log("browser: %s", u); }
int  sys_lan_ip(char *o, size_t n) { snprintf(o, n, "127.0.0.1"); return 0; }
int  sys_install_init(void) { return 0; }
void sys_random(void *p, size_t n) { if (getrandom(p, n, 0) != (ssize_t)n) abort(); }

int sys_install(const char *url, const char *name) {
    (void)name;
    const char *hook = getenv("INSTALL_HOOK");
    if (!hook) return 0;
    if (fork() == 0) {
        for (int i = 3; i < 256; i++) close(i);
        execl(hook, hook, url, (char *)NULL);
        _exit(1);
    }
    return 0;
}
