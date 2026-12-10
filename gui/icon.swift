// Draws the app's icon and writes AppIcon.icns beside this file:
//   swift icon.swift
// A circle in four parts on navy: the two on the left dark grey, the top
// right white, the bottom right red into orange. A puffin's face, roughly.
import AppKit

func draw(_ size: Int) -> Data {
    let s = CGFloat(size)
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: size, pixelsHigh: size, bitsPerSample: 8,
                               samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
                               bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    let ctx = NSGraphicsContext.current!.cgContext
    func rgb(_ hex: Int) -> CGColor {
        CGColor(red: CGFloat((hex >> 16) & 0xff) / 255, green: CGFloat((hex >> 8) & 0xff) / 255, blue: CGFloat(hex & 0xff) / 255, alpha: 1)
    }
    // The system's shape for an icon: a rounded square inside a margin.
    let tile = CGRect(x: s * 0.1, y: s * 0.1, width: s * 0.8, height: s * 0.8)
    ctx.addPath(CGPath(roundedRect: tile, cornerWidth: s * 0.18, cornerHeight: s * 0.18, transform: nil))
    ctx.clip()
    let space = CGColorSpaceCreateDeviceRGB()
    ctx.drawLinearGradient(CGGradient(colorsSpace: space, colors: [rgb(0x16264d), rgb(0x0b1430)] as CFArray, locations: nil)!,
                           start: CGPoint(x: 0, y: tile.maxY), end: CGPoint(x: 0, y: tile.minY), options: [])

    let centre = CGPoint(x: s / 2, y: s / 2)
    let radius = s * 0.27, gap = s * 0.022
    // A quarter, moved out from the middle by half the gap each way.
    func quarter(_ dx: CGFloat, _ dy: CGFloat) -> CGPath {
        let path = CGMutablePath()
        let corner = CGPoint(x: centre.x + dx * gap / 2, y: centre.y + dy * gap / 2)
        // The arc is the one circle's, so the four still make a circle.
        let reach = (radius * radius - gap * gap / 4).squareRoot()
        path.move(to: corner)
        path.addLine(to: CGPoint(x: centre.x + dx * reach, y: corner.y))
        let from = atan2(dy * gap / 2, dx * reach), to = atan2(dy * reach, dx * gap / 2)
        path.addArc(center: centre, radius: radius, startAngle: from, endAngle: to, clockwise: dx * dy < 0)
        path.closeSubpath()
        return path
    }
    for (dx, dy, colour) in [(-1.0, 1.0, 0x3b3f4a), (-1.0, -1.0, 0x3b3f4a), (1.0, 1.0, 0xf5f4f0)] {
        ctx.addPath(quarter(dx, dy))
        ctx.setFillColor(rgb(colour))
        ctx.fillPath()
    }
    ctx.saveGState()
    ctx.addPath(quarter(1, -1))
    ctx.clip()
    ctx.drawLinearGradient(CGGradient(colorsSpace: space, colors: [rgb(0xe02d2d), rgb(0xff9a1f)] as CFArray, locations: nil)!,
                           start: CGPoint(x: centre.x, y: centre.y), end: CGPoint(x: centre.x + radius * 0.75, y: centre.y - radius * 0.75),
                           options: [.drawsBeforeStartLocation, .drawsAfterEndLocation])
    ctx.restoreGState()
    NSGraphicsContext.current = nil
    return rep.representation(using: .png, properties: [:])!
}

let here = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
let set = FileManager.default.temporaryDirectory.appendingPathComponent("AppIcon.iconset")
try? FileManager.default.removeItem(at: set)
try FileManager.default.createDirectory(at: set, withIntermediateDirectories: true)
for points in [16, 32, 128, 256, 512] {
    try draw(points).write(to: set.appendingPathComponent("icon_\(points)x\(points).png"))
    try draw(points * 2).write(to: set.appendingPathComponent("icon_\(points)x\(points)@2x.png"))
}
let make = Process()
make.executableURL = URL(fileURLWithPath: "/usr/bin/iconutil")
make.arguments = ["-c", "icns", set.path, "-o", here.appendingPathComponent("AppIcon.icns").path]
try make.run()
make.waitUntilExit()
if let preview = CommandLine.arguments.dropFirst().first { try draw(512).write(to: URL(fileURLWithPath: preview)) }
