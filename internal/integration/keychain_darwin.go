package integration

// The Objective-C lives here and not in a .m file. A second package with
// one makes the linker warn that libobjc is named twice.

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Security -framework Cocoa
#import <Cocoa/Cocoa.h>
#import <Security/Security.h>

static NSDictionary *query(const char *name) {
    return @{(id)kSecClass: (id)kSecClassGenericPassword,
             (id)kSecAttrService: @"com.amohamed0.relay",
             (id)kSecAttrAccount: [NSString stringWithUTF8String:name]};
}

static char *relayReadKey(const char *name) {
    @autoreleasepool {
        NSMutableDictionary *item = [NSMutableDictionary dictionaryWithDictionary:query(name)];
        item[(id)kSecReturnData] = @YES;
        CFTypeRef result = NULL;
        if (SecItemCopyMatching((CFDictionaryRef)item, &result) != errSecSuccess) return NULL;
        NSString *key = [[[NSString alloc] initWithData:(NSData *)result encoding:NSUTF8StringEncoding] autorelease];
        CFRelease(result);
        return key ? strdup(key.UTF8String) : NULL;
    }
}

// Asks only whether the item exists. Without kSecReturnData the secret is never read.
static int relayHasKey(const char *name) {
    @autoreleasepool {
        return SecItemCopyMatching((CFDictionaryRef)query(name), NULL) == errSecSuccess;
    }
}

// Run on the main thread. The secret stays out of WebKit, process arguments
// and the Wails debug log. Only success, cancellation or failure returns.
static int relayEditKey(const char *name, int removeKey) {
    @autoreleasepool {
        NSMutableDictionary *item = [NSMutableDictionary dictionaryWithDictionary:query(name)];
        NSAlert *alert = [[[NSAlert alloc] init] autorelease];
        alert.messageText = [NSString stringWithFormat:@"%@ the %s credential in Keychain?",
                             removeKey ? @"Remove" : @"Save", name];
        [alert addButtonWithTitle:removeKey ? @"Remove" : @"Save"];
        [alert addButtonWithTitle:@"Cancel"];
        NSSecureTextField *field = nil;
        if (!removeKey) {
            field = [[[NSSecureTextField alloc] initWithFrame:NSMakeRect(0, 0, 320, 24)] autorelease];
            field.placeholderString = @"Paste a key or token";
            alert.accessoryView = field;
            alert.window.initialFirstResponder = field;
        }
        if ([alert runModal] != NSAlertFirstButtonReturn) return 1;
        if (removeKey) {
            OSStatus status = SecItemDelete((CFDictionaryRef)item);
            return status == errSecSuccess || status == errSecItemNotFound ? 0 : -1;
        }
        NSString *key = [field.stringValue stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
        if (!key.length) return -1;
        NSDictionary *value = @{(id)kSecValueData: [key dataUsingEncoding:NSUTF8StringEncoding]};
        OSStatus status = SecItemUpdate((CFDictionaryRef)item, (CFDictionaryRef)value);
        if (status == errSecItemNotFound) {
            [item addEntriesFromDictionary:value];
            status = SecItemAdd((CFDictionaryRef)item, NULL);
        }
        return status == errSecSuccess ? 0 : -1;
    }
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

func readKey(account string) string {
	name := C.CString(account)
	defer C.free(unsafe.Pointer(name))
	value := C.relayReadKey(name)
	if value == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(value))
	return C.GoString(value)
}

func hasKey(account string) bool {
	name := C.CString(account)
	defer C.free(unsafe.Pointer(name))
	return C.relayHasKey(name) != 0
}

func editKey(account string, remove bool) (bool, error) {
	name := C.CString(account)
	defer C.free(unsafe.Pointer(name))
	var forget C.int
	if remove {
		forget = 1
	}
	switch C.relayEditKey(name, forget) {
	case 0:
		return true, nil
	case 1:
		return false, nil
	default:
		return false, errors.New("could not update Keychain. Check the credential and unlock your login keychain")
	}
}
