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
    @State private var searchPresented = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if editing {
                ScrollView {
                    VStack(alignment: .leading, spacing: 8) {
                        Button {
                            colors.toggle()
                        } label: {
                            Label(colors ? "Search by text" : "Search by color", systemImage: colors ? "magnifyingglass" : "paintpalette")
                                .frame(maxWidth: .infinity, minHeight: 48, alignment: .leading)
                        }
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
                    }.padding(.horizontal, 20).padding(.vertical, 8)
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
        }
        .onChange(of: nav.mode) { _, tab in
            if tab == .search && !nav.search.isEmpty { text = nav.search; editing = false }
        }
        .navigationTitle("Search").inlineTitle()
        .searchable(text: Binding(get: { text }, set: { value in
            // Collapsing the system search field can send an empty edit after submission.
            // Preserve the submitted query while results are displayed.
            if !value.isEmpty || editing || searchPresented { text = value }
        }), isPresented: $searchPresented, prompt: Text(colors ? "Describe it too (optional)…" : "Search images, collections, or users"))
        .onSubmit(of: SubmitTriggers.search) { submit(colors ? "color" : "images") }
        .onChange(of: searchPresented) { _, presented in
            if presented {
                if text.isEmpty && !editing { text = nav.search }
                editing = true
            }
        }
        .onChange(of: text) { _, value in
            if searchPresented && value != nav.search { editing = true }
        }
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
        searchPresented = false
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
                .id(nav.searchType + nav.search)
        }
    }
}
