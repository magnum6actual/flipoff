import XCTest
@testable import FlipboardCore

final class CoreTests: XCTestCase {
    // A real "show" event as produced by flipboardd.
    let json = """
    {"type":"show","seq":3,"showAt":1000,"cols":3,"rows":1,"from":["AB "],"to":["AX "],
     "tiles":[{"i":1,"d":25,"s":"QRS","k":"012"}],"duration":710,"tick":70,"settle":450,
     "palette":["#00AAFF","#00FFCC","#FFFFFF"],"accent":"#00FF7F","messageId":"abc",
     "paused":false,"index":1,"count":7,"override":false,"label":"2 / 7"}
    """

    func testDecodeShow() throws {
        guard case let .show(ev) = try ServerMessage.decode(Data(json.utf8)) else { return XCTFail() }
        XCTAssertEqual(ev.seq, 3)
        XCTAssertEqual(ev.tiles.first?.s, "QRS")
        XCTAssertEqual(ev.status.label, "2 / 7")
    }

    func testTileTimeline() throws {
        guard case let .show(ev) = try ServerMessage.decode(Data(json.utf8)) else { return XCTFail() }
        let p = PreparedShow(ev)
        XCTAssertEqual(p.tile(0, at: 0).char, "A")              // unchanged tile
        XCTAssertEqual(p.tile(1, at: 10).char, "B")             // before its delay
        XCTAssertEqual(p.tile(1, at: 25), TileVisual(char: "Q", color: "#00AAFF", tilt: 0))
        XCTAssertEqual(p.tile(1, at: 25 + 70 * 2 + 1), TileVisual(char: "S", color: "#FFFFFF", tilt: 0))
        let landed = p.tile(1, at: 25 + 70 * 3 + 150)
        XCTAssertEqual(landed.char, "X")
        XCTAssertEqual(landed.tilt, 1, accuracy: 0.001)         // peak of settle wobble
        XCTAssertEqual(p.tile(1, at: 10_000).tilt, 0)
        XCTAssertEqual(p.endTime, 1710)
    }

    func testPictureColors() throws {
        let pic = """
        {"type":"show","seq":4,"showAt":0,"cols":3,"rows":1,"from":["   "],"to":["   "],
         "tiles":[{"i":0,"d":0,"s":"AB","k":"10"}],"duration":600,"tick":70,"settle":450,
         "palette":["#00AAFF","#00FFCC"],"accent":"#00FF7F","paused":false,"index":-1,"count":0,
         "override":true,"label":"LIVE","fromColors":[" B "],"toColors":["RB."],
         "colors":{"R":"#FF2D00","B":"#00AAFF"}}
        """
        guard case let .show(ev) = try ServerMessage.decode(Data(pic.utf8)) else { return XCTFail() }
        let p = PreparedShow(ev)
        XCTAssertEqual(p.tile(0, at: 0).color, "#00FFCC")     // scrambling
        XCTAssertEqual(p.tile(0, at: 1_000).color, "#FF2D00") // landed on red
        XCTAssertEqual(p.tile(1, at: 0).color, "#00AAFF")     // unchanged blue tile
        XCTAssertNil(p.tile(2, at: 1_000).color)              // empty tile
        XCTAssertNil(PreparedShow(localBoard(["hi"])).tile(0, at: 0).color)
    }

    func testClockSyncPicksFastestSample() {
        var c = ClockSync()
        c.add(t0: 0, server: 5_000, t1: 100)    // rtt 100 → offset 4950
        c.add(t0: 200, server: 5_210, t1: 210)  // rtt 10  → offset 5005
        XCTAssertEqual(c.offset, 5005)
        XCTAssertEqual(c.bestRTT, 10)
    }

    func testOtherMessages() throws {
        let w = #"{"type":"welcome","server":{"id":"x","name":"Mac mini","version":"1","protocol":1},"clientId":"c"}"#
        XCTAssertEqual(try ServerMessage.decode(Data(w.utf8)), .welcome(ServerInfo(id: "x", name: "Mac mini", version: "1", protocol: 1)))
        let p = #"{"type":"pong","t0":1,"server":2}"#
        XCTAssertEqual(try ServerMessage.decode(Data(p.utf8)), .pong(t0: 1, server: 2))
        XCTAssertTrue(ClientMessage.command("next").encoded().contains(#""action":"next""#))
    }

    func testLocalBoardAndColors() {
        let ev = localBoard(["hi"], cols: 6, rows: 3)
        XCTAssertEqual(ev.to, ["      ", "  HI  ", "      "])
        XCTAssertTrue(isLight("#FFFFFF"))
        XCTAssertFalse(isLight("#00AAFF"))
        XCTAssertNil(parseHex("blue"))
    }
}
