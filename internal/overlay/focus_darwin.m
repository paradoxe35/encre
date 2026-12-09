#import <Cocoa/Cocoa.h>
#import <objc/runtime.h>
#include <dlfcn.h>

// Changing a window's class breaks AppKit's key-value observers of it, which then throw when the
// window is freed, so GLFW's class is hooked once and only windows marked with a role act otherwise.
typedef enum { EncreRoleNone, EncreRoleIndicator, EncreRoleFrameless } EncreRole;
static char encre_role_key;

static EncreRole encre_role(id window) {
    return (EncreRole)[objc_getAssociatedObject(window, &encre_role_key) intValue];
}

static IMP encre_original_key, encre_original_main, encre_original_minimize, encre_original_zoom;

static BOOL encre_can_become_key(id self, SEL _cmd) {
    if (encre_role(self) == EncreRoleIndicator) return NO;
    return ((BOOL (*)(id, SEL))encre_original_key)(self, _cmd);
}

static BOOL encre_can_become_main(id self, SEL _cmd) {
    if (encre_role(self) == EncreRoleIndicator) return NO;
    return ((BOOL (*)(id, SEL))encre_original_main)(self, _cmd);
}

// A borderless window has no minimize button, so the Window menu's Minimize and Zoom, which press
// it, only beep; Minimize is made to minimize, and Zoom, for a window of fixed size, does nothing.
static void encre_perform_minimize(id self, SEL _cmd, id sender) {
    if (encre_role(self) == EncreRoleFrameless) {
        [self miniaturize:sender];
        return;
    }
    ((void (*)(id, SEL, id))encre_original_minimize)(self, _cmd, sender);
}

static void encre_perform_zoom(id self, SEL _cmd, id sender) {
    if (encre_role(self) == EncreRoleFrameless) return;
    ((void (*)(id, SEL, id))encre_original_zoom)(self, _cmd, sender);
}

static IMP encre_hook(Class cls, SEL sel, IMP imp, const char* types) {
    IMP original = class_getMethodImplementation(cls, sel);
    if (!class_addMethod(cls, sel, imp, types)) {
        method_setImplementation(class_getInstanceMethod(cls, sel), imp);
    }
    return original;
}

// [window class] is GLFW's own class even while key-value observing has swapped in a subclass.
static void encre_set_role(NSWindow* window, EncreRole role) {
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        Class cls = [window class];
        encre_original_key = encre_hook(cls, @selector(canBecomeKeyWindow), (IMP)encre_can_become_key, "c@:");
        encre_original_main = encre_hook(cls, @selector(canBecomeMainWindow), (IMP)encre_can_become_main, "c@:");
        encre_original_minimize = encre_hook(cls, @selector(performMiniaturize:), (IMP)encre_perform_minimize, "v@:@");
        encre_original_zoom = encre_hook(cls, @selector(performZoom:), (IMP)encre_perform_zoom, "v@:@");
    });
    objc_setAssociatedObject(window, &encre_role_key, @(role), OBJC_ASSOCIATION_RETAIN_NONATOMIC);
}

void encre_overlay_no_focus(void* window) {
    NSWindow* w = (__bridge NSWindow*)window;
    encre_set_role(w, EncreRoleIndicator);
    [w setLevel:NSStatusWindowLevel];
    [w setCollectionBehavior:NSWindowCollectionBehaviorCanJoinAllSpaces
        | NSWindowCollectionBehaviorStationary
        | NSWindowCollectionBehaviorIgnoresCycle
        | NSWindowCollectionBehaviorFullScreenAuxiliary];
}

// Private API (Terminal, iTerm2 use it) looked up at run time; without it only the blur is lost.
typedef void* (*connection_fn)(void);
typedef int32_t (*blur_fn)(void*, NSInteger, int32_t);
static connection_fn connection = NULL;
static blur_fn blur = NULL;

static int encre_overlay_can_blur(void) {
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        connection = (connection_fn)dlsym(RTLD_DEFAULT, "CGSDefaultConnectionForThread");
        blur = (blur_fn)dlsym(RTLD_DEFAULT, "CGSSetWindowBackgroundBlurRadius");
    });
    return connection != NULL && blur != NULL;
}

static void encre_overlay_blur(NSWindow* window, int radius) {
    if (encre_overlay_can_blur()) {
        blur(connection(), [window windowNumber], radius);
    }
}

// Matches the Backdrop constants in overlay.go.
int encre_overlay_backdrop(void) {
    @autoreleasepool {
        if ([[NSWorkspace sharedWorkspace] accessibilityDisplayShouldReduceTransparency]) {
            return 0;
        }
        return encre_overlay_can_blur() ? 2 : 1;
    }
}

void encre_overlay_opacity(uintptr_t window, double opacity) {
    [(__bridge NSWindow*)(void*)window setAlphaValue:opacity];
}

// GLFW places windows from the top left of the primary screen, Cocoa from its bottom left.
void encre_overlay_panel(uintptr_t window, int x, int y, int width, int height, int radius, int glass) {
    @autoreleasepool {
        NSWindow* w = (__bridge NSWindow*)(void*)window;
        [w setCollectionBehavior:[w collectionBehavior]
            | NSWindowCollectionBehaviorCanJoinAllSpaces
            | NSWindowCollectionBehaviorIgnoresCycle
            | NSWindowCollectionBehaviorFullScreenAuxiliary];

        CGFloat top = NSMaxY([[[NSScreen screens] firstObject] frame]);
        [w setFrame:NSMakeRect(x, top - y - height, width, height) display:YES];

        [w setOpaque:NO];
        [w setBackgroundColor:[NSColor clearColor]];
        NSView* view = [w contentView];
        [view setWantsLayer:YES];
        [[view layer] setCornerRadius:radius];
        [[view layer] setMasksToBounds:YES];
        if (glass) {
            encre_overlay_blur(w, 24);
        }
        [w invalidateShadow];
    }
}

// Rounds and glazes an app window in place, as encre_overlay_panel does a panel.
void encre_overlay_frame(uintptr_t window, int radius, int glass) {
    @autoreleasepool {
        NSWindow* w = (__bridge NSWindow*)(void*)window;
        encre_set_role(w, EncreRoleFrameless);
        [w setOpaque:NO];
        [w setBackgroundColor:[NSColor clearColor]];
        NSView* view = [w contentView];
        [view setWantsLayer:YES];
        [[view layer] setCornerRadius:radius];
        [[view layer] setMasksToBounds:YES];
        // A radius of 0 turns the window's blur off for good, so a solid window is left alone.
        if (glass) {
            encre_overlay_blur(w, 24);
        }
        [w setHasShadow:YES];
        [w invalidateShadow];
        // The shadow follows what is drawn, and the first frame comes after this.
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 150 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
            [w invalidateShadow];
        });
        // AppKit leaves borderless windows out of the Window menu and the Dock's window list.
        [NSApp addWindowsItem:w title:@"Encre" filename:NO];
    }
}

static int focused_window_centre(int* x, int* y) {
    AXUIElementRef system = AXUIElementCreateSystemWide();
    AXUIElementRef app = NULL;
    AXUIElementRef window = NULL;
    AXValueRef position = NULL;
    AXValueRef size = NULL;
    int found = 0;

    if (AXUIElementCopyAttributeValue(system, kAXFocusedApplicationAttribute, (CFTypeRef*)&app) == kAXErrorSuccess
        && AXUIElementCopyAttributeValue(app, kAXFocusedWindowAttribute, (CFTypeRef*)&window) == kAXErrorSuccess
        && AXUIElementCopyAttributeValue(window, kAXPositionAttribute, (CFTypeRef*)&position) == kAXErrorSuccess
        && AXUIElementCopyAttributeValue(window, kAXSizeAttribute, (CFTypeRef*)&size) == kAXErrorSuccess) {
        CGPoint origin;
        CGSize extent;
        if (AXValueGetValue(position, kAXValueTypeCGPoint, &origin) && AXValueGetValue(size, kAXValueTypeCGSize, &extent)) {
            *x = (int)(origin.x + extent.width / 2);
            *y = (int)(origin.y + extent.height / 2);
            found = 1;
        }
    }

    if (size) CFRelease(size);
    if (position) CFRelease(position);
    if (window) CFRelease(window);
    if (app) CFRelease(app);
    CFRelease(system);
    return found;
}

int encre_overlay_focus_point(int* x, int* y) {
    if (focused_window_centre(x, y)) {
        return 1;
    }
    CGEventRef event = CGEventCreate(NULL);
    if (event == NULL) {
        return 0;
    }
    CGPoint location = CGEventGetLocation(event);
    CFRelease(event);
    *x = (int)location.x;
    *y = (int)location.y;
    return 1;
}
