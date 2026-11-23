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

struct WordmarkButton: View {
    let home: () -> Void
    var body: some View {
        Button(action: home) {
            Image("Wordmark", bundle: .module).renderingMode(.template).resizable()
                .aspectRatio(2510.0 / 388.0, contentMode: .fit).frame(height: 20)
                .padding(.horizontal, 16).frame(minHeight: 42)
                .background(CurrentsStyle.surface.opacity(0.94)).clipShape(Capsule())
                .shadow(color: .black.opacity(0.12), radius: 1, y: 1)
        }.buttonStyle(.plain).accessibilityLabel("Go to home")
    }
}

struct PageHeader: View {
    let home: () -> Void
    var back: (() -> Void)? = nil
    var historyKey = ""
    var body: some View {
        ZStack {
            LinearGradient(colors: [CurrentsStyle.paper.opacity(0.8), CurrentsStyle.paper.opacity(0)],
                           startPoint: .top, endPoint: .bottom).allowsHitTesting(false)
            WordmarkButton(home: home)
            if let back {
                HStack {
                    Button(action: back) {
                        Image(systemName: "arrow.left").frame(width: 48, height: 48)
                            #if !SKIP
                            .contentShape(Rectangle())
                            #endif
                    }.buttonStyle(.plain).accessibilityLabel("Go back").accessibilityIdentifier("back-" + historyKey)
                    Spacer()
                }
            }
        }.frame(height: 64)
    }
}

struct FlowIcon: View {
    let level: String
    var body: some View {
        GeometryReader { geometry in
            let width = geometry.size.width
            let radius = width * 0.42
            let center = width / 2
            Path { path in
                for i in 0..<7 {
                    for step in 0...12 {
                        let y = center - radius + 2 * radius * CGFloat(step) / 12
                        let x = center - radius * 1.1 + CGFloat(i) * radius * 2.2 / 6
                        let noise = sin(Double(step) * 0.45 + Double(i)) * (level == "-1" ? 2.2 : level == "1" ? 0.2 : 0.9)
                        let point = CGPoint(x: x + sin(y * 0.05 + 0.4) * width * 0.1 + noise, y: y)
                        if step == 0 { path.move(to: point) } else { path.addLine(to: point) }
                    }
                }
            }.stroke(CurrentsStyle.fill, lineWidth: 1.5).clipShape(Circle().inset(by: width * 0.08))
        }.frame(width: 40, height: 40)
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
    func mobilePage() -> some View {
        self
        #if os(iOS) || SKIP
            .toolbar(.hidden, for: .navigationBar)
        #endif
    }
}
