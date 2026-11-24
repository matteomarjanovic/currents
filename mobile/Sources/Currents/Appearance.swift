import SwiftUI

enum CurrentsStyle {
    static let paper = Color("Paper", bundle: .module)
    static let wash = Color("Wash", bundle: .module)
    static let ink = Color("Ink", bundle: .module)
    static let fill = Color("ButtonFill", bundle: .module)
    static let surface = Color("Surface", bundle: .module)
    static let muted = Color("Muted", bundle: .module)
    static let subtle = Color("Subtle", bundle: .module)

    #if os(iOS)
    static let tabAccent = Color("TabAccent", bundle: .module)
    #endif

    static func font(_ size: CGFloat, relativeTo: Font.TextStyle = .body) -> Font {
        Font.custom("InstrumentSans-Regular", size: size, relativeTo: relativeTo)
    }
}

enum FeedLevel: String, CaseIterable {
    case personal = "Personal", general = "General", newWorlds = "New worlds"

    var value: String {
        switch self {
        case .personal: return "1"
        case .general: return "0"
        case .newWorlds: return "-1"
        }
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
    func inlineTitle() -> some View {
        #if os(iOS) || SKIP
        self.navigationBarTitleDisplayMode(.inline)
        #else
        self
        #endif
    }
}

#if os(iOS)
extension View {
    @ViewBuilder func tabBarLegibility() -> some View {
        if #available(iOS 26, *) {
            scrollEdgeEffectStyle(.hard, for: .bottom)
        } else {
            toolbarBackground(CurrentsStyle.surface, for: .tabBar)
                .toolbarBackground(.visible, for: .tabBar)
        }
    }
}
#endif
