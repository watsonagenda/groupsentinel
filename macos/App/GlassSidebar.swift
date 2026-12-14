import AppKit
import SwiftUI

extension View {
    func glassSidebar() -> some View {
        modifier(GlassSidebarModifier())
    }
}

/// macOS 15–25 的导航层仿制玻璃；macOS 26+ 用系统 Liquid Glass。
struct GlassSidebarModifier: ViewModifier {
    func body(content: Content) -> some View {
        #if compiler(>=6.2)
        if #available(macOS 26.0, *) {
            content.glassEffect()
        } else {
            content.background(GlassSidebarSurface())
        }
        #else
        content.background(GlassSidebarSurface())
        #endif
    }
}

private struct GlassSidebarSurface: NSViewRepresentable {
    func makeNSView(context: Context) -> NSVisualEffectView {
        let view = NSVisualEffectView()
        view.material = .sidebar
        view.blendingMode = .behindWindow
        view.state = .followsWindowActiveState
        view.wantsLayer = true
        view.layer?.cornerRadius = 0
        return view
    }

    func updateNSView(_ nsView: NSVisualEffectView, context: Context) {}
}
