import SwiftUI

struct NewCollectionView: View {
    let api: CurrentsAPI
    let message: (Error) -> String
    var saveAfterCreating = false
    var fixedParent: CollectionItem? = nil
    let created: (CollectionItem) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var description = ""
    @State private var busy = false
    @State private var problem: String?

    private var trimmedName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        Form {
            TextField("Collection name", text: $name)
                .submitLabel(.done).onSubmit { create() }
            TextField("Collection description", text: $description, axis: .vertical)
                #if !SKIP
                .lineLimit(2...5)
                #endif
                .accessibilityLabel("Collection description")
            if saveAfterCreating {
                Text("The image will be saved to this collection.").font(.footnote).foregroundStyle(.secondary)
            }
            if let problem { Text(problem) }
        }
        .disabled(busy)
        .navigationTitle(fixedParent == nil ? "New collection" : "New section")
        .inlineTitle()
        .toolbar {
            if !saveAfterCreating {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(busy) }
            }
            ToolbarItem(placement: .confirmationAction) {
                Button(busy ? "Creating…" : "Create", action: create)
                    .sheetConfirmationStyle().disabled(trimmedName.isEmpty || busy)
            }
        }
        .interactiveDismissDisabled(busy)
    }

    private func create() {
        let name = trimmedName
        guard !name.isEmpty, !busy else { return }
        busy = true
        problem = nil
        Task {
            defer { busy = false }
            do {
                created(try await api.createCollection(name, parent: fixedParent?.uri ?? "",
                    description: description.trimmingCharacters(in: .whitespacesAndNewlines)))
            }
            catch { problem = message(error) }
        }
    }
}

func destinationName(_ item: CollectionItem, among items: [CollectionItem]) -> String {
    if let parent = items.first(where: { $0.uri == item.parentUri }) { return parent.name + " / " + item.name }
    return item.name
}
