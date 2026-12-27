/* Stands in for the console on Linux, to test everything but the system calls.
 * "Installing" downloads the URL in ranges with curl, as the console does. */
#include "app.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/random.h>
#include <unistd.h>

const char *const SYS_DATA_DIR = "/tmp/delos-ps-host";

void sys_boot(void) { app_log("boot: host build"); }
void sys_notify(const char *t) { app_log("notify: %s", t); }
void sys_open_browser(const char *u) { app_log("browser: %s", u); }
int  sys_lan_ip(char *o, size_t n) { snprintf(o, n, "127.0.0.1"); return 0; }
int  sys_install_init(void) { return 0; }
int  sys_is_installed(const char *id) { return !strcmp(id, "CUSA00001"); }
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
