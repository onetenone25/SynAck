//go:build android

package platform

/*
#include <arpa/inet.h>
#include <dlfcn.h>
#include <ifaddrs.h>
#include <net/if.h>
#include <netinet/in.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/system_properties.h>

typedef struct {
	char name[64];
	int family;        // AF_INET or AF_INET6
	unsigned char ip[16];
	unsigned char mask[16];
	int has_mask;
} synack_raw_addr;

typedef int (*getifaddrs_fn)(struct ifaddrs **);
typedef void (*freeifaddrs_fn)(struct ifaddrs *);

static int synack_android_getifaddrs(synack_raw_addr **out_list, int *out_count) {
	*out_list = NULL;
	*out_count = 0;

	// Use dlsym so the binary remains compatible with Android 6.0 (API 23) while
	// using Bionic's SELinux-allowed getifaddrs() on Android 7-15 (API 24+).
	getifaddrs_fn fn_get = (getifaddrs_fn)dlsym(RTLD_DEFAULT, "getifaddrs");
	freeifaddrs_fn fn_free = (freeifaddrs_fn)dlsym(RTLD_DEFAULT, "freeifaddrs");
	if (fn_get == NULL || fn_free == NULL) {
		return -2;
	}

	struct ifaddrs *ifap = NULL;
	if (fn_get(&ifap) != 0 || ifap == NULL) {
		return -1;
	}

	int cap = 32;
	int count = 0;
	synack_raw_addr *arr = (synack_raw_addr *)calloc((size_t)cap, sizeof(synack_raw_addr));
	if (arr == NULL) {
		fn_free(ifap);
		return -1;
	}

	for (struct ifaddrs *ifa = ifap; ifa != NULL; ifa = ifa->ifa_next) {
		if (ifa->ifa_addr == NULL || ifa->ifa_name == NULL) {
			continue;
		}
		if ((ifa->ifa_flags & IFF_UP) == 0 || (ifa->ifa_flags & IFF_LOOPBACK) != 0) {
			continue;
		}
		int fam = ifa->ifa_addr->sa_family;
		if (fam != AF_INET && fam != AF_INET6) {
			continue;
		}
		if (count >= cap) {
			cap *= 2;
			synack_raw_addr *grown = (synack_raw_addr *)realloc(arr, (size_t)cap * sizeof(synack_raw_addr));
			if (grown == NULL) {
				break;
			}
			arr = grown;
		}
		synack_raw_addr *dst = &arr[count];
		memset(dst, 0, sizeof(*dst));
		strncpy(dst->name, ifa->ifa_name, sizeof(dst->name) - 1);
		dst->family = fam;

		if (fam == AF_INET) {
			struct sockaddr_in *sin = (struct sockaddr_in *)ifa->ifa_addr;
			memcpy(dst->ip, &sin->sin_addr, 4);
			if (ifa->ifa_netmask != NULL && ifa->ifa_netmask->sa_family == AF_INET) {
				struct sockaddr_in *nm = (struct sockaddr_in *)ifa->ifa_netmask;
				memcpy(dst->mask, &nm->sin_addr, 4);
				dst->has_mask = 1;
			}
		} else {
			struct sockaddr_in6 *sin6 = (struct sockaddr_in6 *)ifa->ifa_addr;
			memcpy(dst->ip, &sin6->sin6_addr, 16);
			if (ifa->ifa_netmask != NULL && ifa->ifa_netmask->sa_family == AF_INET6) {
				struct sockaddr_in6 *nm6 = (struct sockaddr_in6 *)ifa->ifa_netmask;
				memcpy(dst->mask, &nm6->sin6_addr, 16);
				dst->has_mask = 1;
			}
		}
		count++;
	}

	fn_free(ifap);
	*out_list = arr;
	*out_count = count;
	return 0;
}

static void synack_android_device_model(char *buf, size_t cap) {
	if (cap == 0) return;
	buf[0] = '\0';
	char model[PROP_VALUE_MAX];
	memset(model, 0, sizeof(model));
	if (__system_property_get("ro.product.model", model) > 0 && model[0] != '\0') {
		strncpy(buf, model, cap - 1);
		buf[cap - 1] = '\0';
	}
}
*/
import "C"

import (
	"net"
	"strings"
	"unsafe"
)

func enumerateRawInterfaceAddrs() ([]rawInterfaceAddr, error) {
	var list *C.synack_raw_addr
	var count C.int
	rc := C.synack_android_getifaddrs(&list, &count)
	if rc == 0 {
		defer C.free(unsafe.Pointer(list))
		n := int(count)
		out := make([]rawInterfaceAddr, 0, n)
		if n > 0 {
			slice := unsafe.Slice(list, n)
			for i := 0; i < n; i++ {
				item := &slice[i]
				name := C.GoString(&item.name[0])
				var ip net.IP
				var mask net.IPMask
				if item.family == C.AF_INET {
					ip = net.IPv4(byte(item.ip[0]), byte(item.ip[1]), byte(item.ip[2]), byte(item.ip[3]))
					if item.has_mask != 0 {
						mask = net.IPv4Mask(byte(item.mask[0]), byte(item.mask[1]), byte(item.mask[2]), byte(item.mask[3]))
					}
				} else {
					b := make([]byte, 16)
					for j := 0; j < 16; j++ {
						b[j] = byte(item.ip[j])
					}
					ip = net.IP(b)
					if item.has_mask != 0 {
						mb := make([]byte, 16)
						for j := 0; j < 16; j++ {
							mb[j] = byte(item.mask[j])
						}
						mask = net.IPMask(mb)
					}
				}
				out = append(out, rawInterfaceAddr{
					Interface: name,
					IP:        ip,
					Mask:      mask,
				})
			}
		}
		return out, nil
	}
	// Fallback for Android 6.0 (API 23) where getifaddrs is unavailable but netlinkrib is allowed.
	return enumerateViaStdNet()
}

func defaultDeviceNamePlatform() string {
	var buf [96]C.char
	C.synack_android_device_model(&buf[0], C.size_t(len(buf)))
	if model := strings.TrimSpace(C.GoString(&buf[0])); model != "" && !strings.EqualFold(model, "localhost") {
		return model
	}
	return "SynAck-Android"
}
