import AppKit

// Capture only the Finder volume window, never the runner's desktop.
let title = CommandLine.arguments[1]
let output = CommandLine.arguments[2]
for _ in 0..<10 {
    Thread.sleep(forTimeInterval: 1)
    let windows = CGWindowListCopyWindowInfo(.optionOnScreenOnly, kCGNullWindowID) as? [[String: Any]] ?? []
    guard let window = windows.first(where: {
        ($0[kCGWindowOwnerName as String] as? String) == "Finder" &&
        ($0[kCGWindowName as String] as? String) == title
    }), let id = window[kCGWindowNumber as String] as? Int else { continue }
    print("Finder bounds:", window[kCGWindowBounds as String] ?? "unknown")
    let capture = Process()
    capture.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
    capture.arguments = ["-x", "-o", "-l", String(id), output]
    try capture.run()
    capture.waitUntilExit()
    exit(capture.terminationStatus)
}
print("Finder volume window not visible or capture not authorized")
exit(1)
