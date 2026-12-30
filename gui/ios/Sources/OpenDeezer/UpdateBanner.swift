import SwiftUI
import UIKit

/// Small dismissible banner shown once per launch when a newer OpenDeezer
/// release is available on GitHub.
struct UpdateBanner: View {
    @EnvironmentObject private var updates: UpdateStore
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        if let info = updates.info, info.hasUpdate, !updates.bannerDismissed {
            HStack(spacing: 10) {
                Image(systemName: "arrow.down.circle.fill")
                    .foregroundStyle(Palette.accent)
                    .accessibilityHidden(true)
                if typeSize.isAccessibilitySize {
                    VStack(alignment: .leading, spacing: 0) { message(info); downloadButton(info) }
                    Spacer(minLength: 0)
                } else {
                    message(info)
                    Spacer(minLength: 8)
                    downloadButton(info)
                }
                Button {
                    updates.bannerDismissed = true
                } label: {
                    Image(systemName: "xmark")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(Color.secondary)
                        .tapTarget()
                }
                .accessibilityLabel("Dismiss")
            }
            .padding(.leading, 14)
            .padding(.trailing, 4)
            .padding(.vertical, 2)
            .background(Palette.card, in: RoundedRectangle(cornerRadius: 22))
            .padding(.horizontal, 12)
            .padding(.top, 6)
        }
    }

    private func message(_ info: UpdateInfo) -> some View {
        Text("OpenDeezer \(info.latest) available")
            .font(.subheadline.weight(.medium))
            .layoutPriority(1)
    }

    private func downloadButton(_ info: UpdateInfo) -> some View {
        Button {
            if let url = URL(string: info.url) { UIApplication.shared.open(url) }
        } label: {
            Text("Download")
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(Palette.accent)
                .lineLimit(1)
                .tapTarget()
        }
    }
}
