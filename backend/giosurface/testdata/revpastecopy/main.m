// rev-paste: dtq_copy of quit_darwin.m on a stand-in board. No pasteboard is
// made, read or written: +[NSPasteboard generalPasteboard] is replaced
// before the call, and the probe exits if that did not take.
#import <AppKit/AppKit.h>
#import <objc/runtime.h>
#include <stdio.h>
#include "quit_darwin.h"

void dtqWillTerminate(void) {}

static NSString *copied;

@interface RevBoard : NSObject
@end
@implementation RevBoard
- (NSInteger)declareTypes:(NSArray *)types owner:(id)owner { return 1; }
- (NSInteger)clearContents { return 1; }
- (BOOL)setString:(NSString *)s forType:(NSString *)type { copied = [s copy]; return YES; }
@end

static id board;
static id standIn(id self, SEL _cmd) { return board; }

int main(void) {
	@autoreleasepool {
		board = [RevBoard new];
		Method m = class_getClassMethod([NSPasteboard class], @selector(generalPasteboard));
		if (m == NULL) return 3;
		method_setImplementation(m, (IMP)standIn);
		if (class_getMethodImplementation(object_getClass([NSPasteboard class]), @selector(generalPasteboard)) != (IMP)standIn) return 3;
		NSData *in = [NSFileHandle.fileHandleWithStandardInput readDataToEndOfFile];
		if (!dtq_copy(in.bytes, (long)in.length)) return 4;
		for (NSUInteger i = 0; i < copied.length; i++) printf("%04x", [copied characterAtIndex:i]);
	}
	return 0;
}
