import XCTest
import Photos
@testable import ClaraBridge

@MainActor
final class ClaraBridgeTests: XCTestCase {
    func testOneShotContinuationResumesOnlyOnce() {
        var values: [String] = []
        let continuation = OneShotContinuation<String> { value in
            values.append(value)
        }

        XCTAssertTrue(continuation.resume(returning: "first"))
        XCTAssertFalse(continuation.resume(returning: "second"))
        XCTAssertEqual(values, ["first"])
    }

    func testAssetMediaTypeNameMapsKnownTypes() {
        let tools = BridgeTools()

        XCTAssertEqual(tools.assetMediaTypeName(PHAssetMediaType.image), "image")
        XCTAssertEqual(tools.assetMediaTypeName(PHAssetMediaType.video), "video")
        XCTAssertEqual(tools.assetMediaTypeName(PHAssetMediaType.audio), "audio")
        XCTAssertEqual(tools.assetMediaTypeName(PHAssetMediaType.unknown), "unknown")
    }

    func testExpandPathExpandsTildeAndEnvironmentVariables() {
        let tools = BridgeTools()
        let home = FileManager.default.homeDirectoryForCurrentUser.path

        XCTAssertEqual(tools.expandPath("~/tmp"), home + "/tmp")
        XCTAssertEqual(tools.expandPath("${HOME}/tmp"), home + "/tmp")
    }

    func testMailboxToolsAreRegistered() {
        let tools = BridgeTools()
        let registeredTools = tools.listTools()
        let toolNames = Set(registeredTools.compactMap { $0["name"] as? String })

        XCTAssertTrue(toolNames.contains("mail_create_mailbox"))
        XCTAssertTrue(toolNames.contains("mail_delete_mailbox"))
        XCTAssertTrue(toolNames.contains("mail_get_mailboxes"))
        XCTAssertTrue(toolNames.contains("mail_list_inbox"))
        XCTAssertTrue(toolNames.contains("mail_get_message"))
        XCTAssertTrue(toolNames.contains("mail_move"))
    }

    func testPhotosToolsAreRegistered() {
        let tools = BridgeTools()
        let registeredTools = tools.listTools()
        let toolNames = Set(registeredTools.compactMap { $0["name"] as? String })

        XCTAssertTrue(toolNames.contains("photos_list_albums"))
        XCTAssertTrue(toolNames.contains("photos_album_assets"))
        XCTAssertTrue(toolNames.contains("photos_album_hashes"))
    }

    func testMailListInboxScriptCompilesWithAndWithoutAccount() {
        let tools = BridgeTools()
        let cases: [(String?, Bool)] = [(nil, true), (nil, false), ("Google", true), ("Google", false)]
        for (account, unread) in cases {
            let source = tools.mailListInboxScript(accountName: account, limit: 5, unreadOnly: unread)
            guard let script = NSAppleScript(source: "with timeout of 30 seconds\n\(source)\nend timeout") else {
                XCTFail("could not create script for account=\(account ?? "nil") unread=\(unread)")
                continue
            }
            var error: NSDictionary?
            script.compileAndReturnError(&error)
            XCTAssertNil(error, "compile failed for account=\(account ?? "nil") unread=\(unread): \(String(describing: error))")
        }
    }

    func testMailDeleteScriptCompilesAndLooksUpPerMailbox() {
        let tools = BridgeTools()
        let source = tools.mailDeleteScript(messageID: "347270")
        // "first message of every mailbox of every account" yields nested lists of missing
        // values, so `id of` fails with -1728 at runtime. The lookup must iterate mailboxes.
        XCTAssertFalse(source.contains("of every mailbox of every account"))
        guard let script = NSAppleScript(source: "with timeout of 30 seconds\n\(source)\nend timeout") else {
            XCTFail("could not create delete script")
            return
        }
        var error: NSDictionary?
        script.compileAndReturnError(&error)
        XCTAssertNil(error, "compile failed: \(String(describing: error))")
    }

    func testMCPToolErrorKeepsMessageOverGRPC() {
        let status = MCPToolError("AppleScript error: boom").makeGRPCStatus()
        XCTAssertEqual(status.code, .unknown)
        XCTAssertEqual(status.message, "AppleScript error: boom")
    }
}
