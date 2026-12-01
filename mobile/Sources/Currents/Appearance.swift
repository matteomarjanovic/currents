import SwiftUI

enum CurrentsStyle {
    static let paper = Color("Paper", bundle: .module)
    static let wash = Color("Wash", bundle: .module)
    static let ink = Color("Ink", bundle: .module)
    static let fill = Color("ButtonFill", bundle: .module)
    static let surface = Color("Surface", bundle: .module)
    static let muted = Color("Muted", bundle: .module)
    static let subtle = Color("Subtle", bundle: .module)

    static func font(_ size: CGFloat, relativeTo: Font.TextStyle = .body) -> Font {
        Font.custom("InstrumentSans-Regular", size: size, relativeTo: relativeTo)
    }
}

#if os(iOS)
struct NativeBarBehavior: ViewModifier {
    @ViewBuilder func body(content: Content) -> some View {
        if #available(iOS 26, *) {
            content
                .scrollEdgeEffectStyle(.automatic, for: .top)
                .tabBarMinimizeBehavior(.onScrollDown)
        } else {
            content
                .toolbarBackground(CurrentsStyle.surface.opacity(0.9), for: .navigationBar, .tabBar)
                .toolbarBackground(.visible, for: .navigationBar, .tabBar)
        }
    }
}
#endif

enum FeedLevel: String, CaseIterable {
    case personal = "Personal", general = "General", newWorlds = "New worlds"

    var value: String {
        switch self {
        case .personal: return "1"
        case .general: return "0"
        case .newWorlds: return "-1"
        }
    }

    func neighbor(_ offset: Int) -> FeedLevel? {
        let levels = FeedLevel.allCases
        guard let index = levels.firstIndex(of: self) else { return nil }
        let next = index + offset
        return levels.indices.contains(next) ? levels[next] : nil
    }
}

struct SolidPill: View {
    let title: String
    var body: some View {
        Text(title).font(CurrentsStyle.font(14)).fontWeight(.semibold)
            .padding(.horizontal, 20).padding(.vertical, 9)
            .foregroundStyle(CurrentsStyle.surface).background(CurrentsStyle.fill).clipShape(Capsule())
    }
}

extension View {
    @ViewBuilder func feedSelectorMaterial() -> some View {
        #if os(iOS)
        if #available(iOS 26, *) {
            glassEffect(.regular, in: Capsule())
        } else {
            background(.regularMaterial, in: Capsule())
        }
        #else
        background(CurrentsStyle.surface, in: Capsule())
        #endif
    }

    func inlineTitle() -> some View {
        #if os(iOS) || SKIP
        self.navigationBarTitleDisplayMode(.inline)
        #else
        self
        #endif
    }
}
