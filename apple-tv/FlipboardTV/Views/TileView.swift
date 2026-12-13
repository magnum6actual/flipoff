import SwiftUI

/// A single split-flap tile. Equatable so SwiftUI skips tiles that didn't
/// change this frame (most of them, most of the time).
struct TileView: View, Equatable {
    let visual: TileVisual
    let size: CGFloat

    var body: some View {
        let hex = visual.color
        ZStack {
            RoundedRectangle(cornerRadius: 3)
                .fill(Color(white: 0.067))
            RoundedRectangle(cornerRadius: 2)
                .fill(hex.map { Color(hex: $0) } ?? Color(white: 0.133))
                .padding(1)
                .shadow(color: .black.opacity(0.5), radius: 1.5, y: 1)
            Text(String(visual.char))
                .font(.custom("HelveticaNeue-Bold", size: size * 0.52))
                .foregroundStyle(hex.map(isLight) == true ? Color(white: 0.067) : .white)
            Rectangle() // the mechanical seam between the two flaps
                .fill(Color.black.opacity(0.3))
                .frame(height: 1)
        }
        .frame(width: size, height: size)
        .rotation3DEffect(.degrees(-8 * visual.tilt), axis: (x: 1, y: 0, z: 0), perspective: 0.5)
    }
}
