//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

static void setDarwinAppIcon(const void *bytes, int length) {
	if (bytes == NULL || length <= 0) {
		return;
	}
	NSData *data = [[NSData alloc] initWithBytes:bytes length:(NSUInteger)length];
	dispatch_async(dispatch_get_main_queue(), ^{
		NSImage *img = [[NSImage alloc] initWithData:data];
		if (img != nil) {
			[NSApp setApplicationIconImage:img];
			[img release];
		}
		[data release];
	});
}
*/
import "C"
import "unsafe"

func setPlatformAppIcon(pngBytes []byte) {
	if len(pngBytes) == 0 {
		return
	}
	C.setDarwinAppIcon(unsafe.Pointer(&pngBytes[0]), C.int(len(pngBytes)))
}
