// Drives Encre on a macOS CI runner: reads its window from the window server, posts input,
// and asks it to quit the way the Dock does.
import AppKit
import CoreGraphics

func windows(pid: Int32) -> [[String: Any]] {
    let list = CGWindowListCopyWindowInfo([.optionAll], kCGNullWindowID) as? [[String: Any]] ?? []
    return list.filter { ($0[kCGWindowOwnerPID as String] as? Int32) == pid && ($0[kCGWindowLayer as String] as? Int) == 0 }
}

// The largest normal window is the settings window.
func settings(pid: Int32) -> (CGRect, Bool)? {
    var best: (CGRect, Bool)?
    for w in windows(pid: pid) {
        guard let b = w[kCGWindowBounds as String] as? [String: CGFloat] else { continue }
        let r = CGRect(x: b["X"]!, y: b["Y"]!, width: b["Width"]!, height: b["Height"]!)
        let on = (w[kCGWindowIsOnscreen as String] as? Bool) ?? false
        if r.width < 300 { continue }
        if best == nil || r.width * r.height > best!.0.width * best!.0.height { best = (r, on) }
    }
    return best
}

func post(_ type: CGEventType, _ p: CGPoint) {
    CGEvent(mouseEventSource: nil, mouseType: type, mouseCursorPosition: p, mouseButton: .left)?.post(tap: .cghidEventTap)
    usleep(30_000)
}

func key(_ code: CGKeyCode, _ flags: CGEventFlags) {
    for down in [true, false] {
        let e = CGEvent(keyboardEventSource: nil, virtualKey: code, keyDown: down)
        e?.flags = flags
        e?.post(tap: .cghidEventTap)
        usleep(30_000)
    }
}

let args = CommandLine.arguments
switch args[1] {
case "window":
    if let (r, on) = settings(pid: Int32(args[2])!) {
        print("\(Int(r.minX)) \(Int(r.minY)) \(Int(r.width)) \(Int(r.height)) \(on ? 1 : 0)")
    } else {
        print("none")
    }
case "click":
    let p = CGPoint(x: Double(args[2])!, y: Double(args[3])!)
    post(.mouseMoved, p); post(.leftMouseDown, p); post(.leftMouseUp, p)
case "drag":
    let a = CGPoint(x: Double(args[2])!, y: Double(args[3])!)
    let b = CGPoint(x: Double(args[4])!, y: Double(args[5])!)
    post(.mouseMoved, a); post(.leftMouseDown, a)
    for i in 1...10 {
        let t = Double(i) / 10
        post(.leftMouseDragged, CGPoint(x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t))
    }
    post(.leftMouseUp, b)
case "cmd":
    // 13 = W, 12 = Q on the US layout the runner uses.
    key(args[2] == "q" ? 12 : 13, .maskCommand)
case "type":
    let src = CGEventSource(stateID: .hidSystemState)
    for scalar in args[2].utf16 {
        for down in [true, false] {
            let e = CGEvent(keyboardEventSource: src, virtualKey: 0, keyDown: down)
            var c = scalar
            e?.keyboardSetUnicodeString(stringLength: 1, unicodeString: &c)
            e?.post(tap: .cghidEventTap)
        }
        usleep(20_000)
    }
case "quit":
    // terminate() sends the quit Apple Event, as the Dock's Quit does.
    let ok = NSRunningApplication(processIdentifier: Int32(args[2])!)?.terminate() ?? false
    print(ok ? "sent" : "not-sent")
case "trusted":
    print(AXIsProcessTrusted() ? "yes" : "no")
default:
    fputs("unknown command\n", stderr)
    exit(2)
}
