import SwiftUI

private func hexValue(_ hex: String) -> Int? {
    guard hex.count == 7, hex.hasPrefix("#") else { return nil }
    let digits = String(hex.dropFirst())
    for digit in digits where !"0123456789abcdefABCDEF".contains(digit) { return nil }
    #if SKIP
    return digits.toIntOrNull(radix: 16)
    #else
    return Int(digits, radix: 16)
    #endif
}

func colorFromHex(_ hex: String) -> Color {
    guard let n = hexValue(hex) else { return CurrentsStyle.muted }
    return Color(red: Double((n >> 16) & 255) / 255, green: Double((n >> 8) & 255) / 255, blue: Double(n & 255) / 255)
}

struct SearchPage: View {
    let signIn: () -> Void
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @State private var text = ""
    @State private var color = ""
    @State private var colors = false
    @State private var editing = true
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text("Search").font(CurrentsStyle.font(22, relativeTo: .title2)).fontWeight(.semibold)
                .accessibilityAddTraits(.isHeader).padding(.horizontal, 16).frame(minHeight: 60)
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass").foregroundStyle(CurrentsStyle.subtle)
                TextField(colors ? "Describe it too (optional)…" : "Search…", text: $text)
                    .focused($focused)
                    .onSubmit { submit(colors ? "color" : "images") }
                Button { colors.toggle(); editing = true } label: {
                    Image(systemName: "paintpalette").frame(width: 48, height: 48)
                }.accessibilityLabel("Search by color")
            }.padding(.leading, 12).background(CurrentsStyle.paper)
                .clipShape(RoundedRectangle(cornerRadius: 12)).padding(.horizontal, 12)
            if editing {
                ScrollView {
                    VStack(alignment: .leading, spacing: 8) {
                        if colors { colorOptions }
                        else {
                            ForEach(["images", "collections", "users"], id: \.self) { type in
                                Button { submit(type) } label: {
                                    Label(trimmed.isEmpty ? "Search \(type)" : "Search \(type) for “\(trimmed)”",
                                          systemImage: type == "images" ? "photo" : type == "users" ? "person.2" : "folder")
                                        .frame(maxWidth: .infinity, minHeight: 48, alignment: .leading)
                                }.disabled(trimmed.isEmpty)
                            }
                        }
                    }.padding(.horizontal, 20).padding(.vertical, 8).padding(.bottom, 72)
                }
            } else {
                results.padding(.top, 12)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .onAppear {
            text = nav.search
            colors = !nav.color.isEmpty
            color = nav.color
            editing = nav.search.isEmpty && nav.color.isEmpty
            focused = editing
        }
        .onChange(of: focused) { _, value in if value { editing = true } }
        .onChange(of: text) { _, value in if value != nav.search { editing = true } }
    }

    private var trimmed: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var validColor: Bool {
        hexValue(color) != nil
    }

    @ViewBuilder private var colorOptions: some View {
        if session.viewer == nil {
            Button("Log in to search by color", action: signIn).frame(minHeight: 48)
        } else {
            TextField("Hex color", text: $color).autocorrectionDisabled().frame(minHeight: 48)
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 44))], spacing: 2) {
                ForEach(["#dc2626","#ea580c","#eab308","#16a34a","#0284c7","#9333ea"], id: \.self) { hex in
                    Button { color = hex } label: {
                        Circle().fill(colorFromHex(hex)).frame(width: 30, height: 30).frame(width: 44, height: 48)
                    }.accessibilityLabel(hex)
                }
            }
            Button("Search this color") { submit("color") }.disabled(!validColor).frame(minHeight: 48)
        }
    }

    private func submit(_ type: String) {
        if type == "color" {
            guard session.viewer != nil else { signIn(); return }
            guard validColor else { return }
        } else if trimmed.isEmpty { return }
        text = trimmed
        nav.search = text
        nav.searchType = type
        nav.color = type == "color" ? color : ""
        focused = false
        editing = false
    }

    @ViewBuilder private var results: some View {
        if nav.searchType == "color" {
            Gallery(endpoint: "searchSavesByColor", query: [URLQueryItem(name: "color", value: nav.color),
                    URLQueryItem(name: "q", value: nav.search)], empty: "No matching images.").id(nav.color + nav.search)
        } else if nav.searchType == "images" {
            Gallery(endpoint: "searchSaves", query: [URLQueryItem(name: "q", value: nav.search)],
                    empty: "No images found.").id(nav.search)
        } else {
            DirectoryResults(query: nav.search, type: nav.searchType)
                .id(nav.searchType + nav.search).padding(.bottom, 64)
        }
    }
}
