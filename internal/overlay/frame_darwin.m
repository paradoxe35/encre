#import <Cocoa/Cocoa.h>

// macOS tracks the drag and keeps the mouse-up, so GLFW is sent one to know the button is up.
void encre_frame_drag(uintptr_t window) {
    @autoreleasepool {
        NSWindow* w = (__bridge NSWindow*)(void*)window;
        NSEvent* down = [NSApp currentEvent];
        if (down == nil || [down type] != NSEventTypeLeftMouseDown || [down window] != w) {
            return;
        }
        [w performWindowDragWithEvent:down];
        NSEvent* up = [NSEvent mouseEventWithType:NSEventTypeLeftMouseUp
                                         location:[down locationInWindow]
                                    modifierFlags:[down modifierFlags]
                                        timestamp:[down timestamp]
                                     windowNumber:[w windowNumber]
                                          context:nil
                                      eventNumber:[down eventNumber]
                                       clickCount:[down clickCount]
                                         pressure:0];
        [NSApp postEvent:up atStart:NO];
    }
}

void encre_frame_minimize(uintptr_t window) {
    [(__bridge NSWindow*)(void*)window miniaturize:nil];
}

void encre_frame_restore(uintptr_t window) {
    NSWindow* w = (__bridge NSWindow*)(void*)window;
    if ([w isMiniaturized]) {
        [w deminiaturize:nil];
    }
}
