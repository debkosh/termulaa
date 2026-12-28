import XCTest

/// Pairs with a scratch server, opens a terminal and types in it.
/// Environment: TEST_RUNNER_SERVER, TEST_RUNNER_CODE, TEST_RUNNER_SHOTS (a folder).
final class SpikeTests: XCTestCase {
    private let env = ProcessInfo.processInfo.environment

    private func shot(_ name: String) throws {
        try XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(filePath: env["SHOTS"]!).appending(path: name + ".png"))
    }

    @MainActor func testPairAndType() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launch()
        XCTAssert(app.textFields["code"].waitForExistence(timeout: 20))
        try shot("1-connect")
        app.open(URL(string: "termulaa://pair?server=\(env["SERVER"]!)&code=\(env["CODE"]!)")!)
        XCTAssert(app.buttons["Pair"].waitForExistence(timeout: 10))
        sleep(1)
        try shot("2-link")
        app.buttons["Pair"].tap()

        XCTAssert(app.buttons["New terminal"].waitForExistence(timeout: 20))
        sleep(2)
        try shot("3-terminals")
        app.buttons["New terminal"].tap()

        let page = app.webViews.firstMatch
        XCTAssert(page.waitForExistence(timeout: 20))
        sleep(4)
        try shot("4-terminal")
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.3)).tap()
        XCTAssert(app.keyboards.firstMatch.waitForExistence(timeout: 10))
        // The keyboard's first-use tip, on a new simulator.
        if app.buttons["Continue"].waitForExistence(timeout: 2) { app.buttons["Continue"].tap() }
        app.typeText("echo typed-$((40+2)) > \"$HOME/typed\"; uname -a; ls -la\n")
        sleep(3)
        try shot("5-typed")
    }
}
