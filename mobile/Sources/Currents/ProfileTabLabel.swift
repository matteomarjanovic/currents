import SwiftUI
#if os(iOS)
import ImageIO
import UIKit
#endif

struct ProfileTabLabel: View {
    let actor: Actor?
    #if os(iOS)
    @State private var portrait: UIImage?
    #endif

    var body: some View {
        Label {
            Text("Profile")
        } icon: {
            #if os(iOS)
            if let portrait { Image(uiImage: portrait).renderingMode(.original) }
            else { Image(systemName: "person.crop.circle") }
            #elseif SKIP
            if let avatar = actor?.avatar, let url = URL(string: avatar), url.scheme == "https" {
                AsyncImage(url: url) { phase in
                    if let image = phase.image { image.resizable().scaledToFill() }
                    else { Image(systemName: "person.crop.circle") }
                }.frame(width: 26, height: 26).clipShape(Circle())
            } else { Image(systemName: "person.crop.circle") }
            #else
            Image(systemName: "person.crop.circle")
            #endif
        }
        #if os(iOS)
        .task(id: actor?.avatar) {
            portrait = nil
            guard let raw = actor?.avatar, let url = URL(string: raw), url.scheme == "https",
                  let (data, _) = try? await URLSession.shared.data(from: url),
                  let source = CGImageSourceCreateWithData(data as CFData, nil),
                  let cg = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                      kCGImageSourceCreateThumbnailFromImageAlways: true,
                      kCGImageSourceCreateThumbnailWithTransform: true,
                      kCGImageSourceThumbnailMaxPixelSize: 90
                  ] as CFDictionary), !Task.isCancelled else { return }
            let size = CGSize(width: 26, height: 26)
            portrait = UIGraphicsImageRenderer(size: size).image { _ in
                UIBezierPath(ovalIn: CGRect(origin: .zero, size: size)).addClip()
                let scale = 26 / CGFloat(min(cg.width, cg.height))
                let w = CGFloat(cg.width) * scale, h = CGFloat(cg.height) * scale
                UIImage(cgImage: cg).draw(in: CGRect(x: (26 - w) / 2, y: (26 - h) / 2, width: w, height: h))
            }.withRenderingMode(.alwaysOriginal)
        }
        #endif
    }
}

struct ActorAvatar: View {
    let actor: Actor
    let size: CGFloat
    var body: some View {
        ZStack {
            CurrentsStyle.muted
            if let raw = actor.avatar, let url = URL(string: raw), url.scheme == "https" {
                AsyncImage(url: url) { phase in
                    if let image = phase.image { image.resizable().scaledToFill() }
                    else { Image(systemName: "person.fill").foregroundStyle(.secondary) }
                }
            } else { Image(systemName: "person.fill").foregroundStyle(.secondary) }
        }.frame(width: size, height: size).clipShape(Circle()).accessibilityHidden(true)
    }
}
