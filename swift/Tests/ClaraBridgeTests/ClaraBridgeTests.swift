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

    private func assertCompiles(_ source: String, _ label: String, file: StaticString = #filePath, line: UInt = #line) {
        guard let script = NSAppleScript(source: "with timeout of 30 seconds\n\(source)\nend timeout") else {
            XCTFail("could not create script for \(label)", file: file, line: line)
            return
        }
        var error: NSDictionary?
        script.compileAndReturnError(&error)
        XCTAssertNil(error, "compile failed for \(label): \(String(describing: error))", file: file, line: line)
    }

    func testMailMessageScriptsCompileAndSearchInboxFirst() {
        let tools = BridgeTools()
        let scripts: [(String, String)] = [
            ("get", tools.mailGetMessageScript(messageID: "42")),
            ("move", tools.mailMoveScript(messageID: "42", targetMailbox: "Archive", accountName: "Exchange")),
            ("flag", tools.mailFlagScript(messageID: "42", flagged: true)),
            ("markRead", tools.mailMarkReadScript(messageID: "42", read: true)),
            ("delete", tools.mailDeleteScript(messageID: "42")),
        ]
        for (label, source) in scripts {
            assertCompiles(source, label)
            let inbox = source.range(of: "mailbox \"Inbox\" of acc")
            let scan = source.range(of: "every mailbox of acc")
            XCTAssertNotNil(inbox, "\(label) should look in Inbox first")
            if let inbox, let scan {
                XCTAssertTrue(inbox.lowerBound < scan.lowerBound, "\(label) scans all mailboxes before Inbox")
            }
        }
    }

    func testMailListInboxUnreadDoesNotUseLazyWhoseReference() {
        let tools = BridgeTools()
        let unread = tools.mailListInboxScript(accountName: "Exchange", limit: 15, unreadOnly: true)
        XCTAssertFalse(unread.contains("whose read status"), "lazy predicate is re-evaluated per property")
        XCTAssertTrue(unread.contains("read status of every message of theInbox"))
        XCTAssertTrue(unread.contains(">= 15"))
    }

    func testMailListInboxExcludeIDsAreNumericAndCompile() {
        let tools = BridgeTools()
        let source = tools.mailListInboxScript(
            accountName: "Exchange", limit: 15, unreadOnly: true,
            excludeIDs: ["347264", "347274", "1; do shell script \"x\"", " 12 ", ""])
        XCTAssertTrue(source.contains("{347264, 347274, 12}"), "only numeric ids survive: \(source)")
        XCTAssertFalse(source.contains("do shell script"))
        assertCompiles(source, "list with excludes")

        let plain = tools.mailListInboxScript(accountName: nil, limit: 5, unreadOnly: true, excludeIDs: [])
        XCTAssertFalse(plain.contains("id of every message"), "no id fetch when nothing is excluded")
        assertCompiles(plain, "list without excludes")
    }

    func testAppleScriptStringExpressionEscapesAndSplitsLines() {
        let tools = BridgeTools()
        let nasty = "He said \"hi\" \\ and left\nsecond line\r\nthird \u{1F600} é"
        let expr = tools.appleScriptStringExpression(nasty)
        XCTAssertFalse(expr.contains("\n"), "newlines must be expressed as linefeed, not raw")
        assertCompiles("return \(expr)", "string expression")
        XCTAssertEqual(tools.appleScriptStringExpression(""), "\"\"")
    }

    func testMailGetMessageScriptReturnsRecipientsAndMyAddresses() {
        let tools = BridgeTools()
        let source = tools.mailGetMessageScript(messageID: "42")
        for needle in ["|to|:", "cc:", "my_addresses:"] {
            XCTAssertTrue(source.contains(needle), "missing \(needle)")
        }
        assertCompiles(source, "get message")
    }

    func testMailCreateDraftScriptsCompile() {
        let tools = BridgeTools()
        let body = "Thanks \"Sam\",\nI will look.\n\\o/"
        let plain = tools.mailCreateDraftScript(
            subject: "Re: \"Q3\" plan", content: body, to: ["a@b.com", "c@d.com"], cc: ["e@f.com"],
            accountName: "Exchange", replyToMessageID: nil)
        assertCompiles(plain, "plain draft")
        XCTAssertTrue(plain.contains("visible:false"), "drafts must not open compose windows")
        XCTAssertFalse(plain.contains("outgoing messages of account"))
        XCTAssertNil(plain.range(of: "\\bsend\\b", options: .regularExpression), "drafts are never sent")

        let reply = tools.mailCreateDraftScript(
            subject: "", content: body, to: [], cc: [], accountName: nil, replyToMessageID: "347408")
        assertCompiles(reply, "reply draft")
        XCTAssertNil(reply.range(of: "\\bsend\\b", options: .regularExpression), "drafts are never sent")
        XCTAssertTrue(reply.contains("wrote:"), "reply quotes the original")
        XCTAssertTrue(reply.contains("first message of (mailbox \"Inbox\" of acc)"), "uses the shared locator")
    }

    func testMCPToolErrorKeepsMessageOverGRPC() {
        let status = MCPToolError("AppleScript error: boom").makeGRPCStatus()
        XCTAssertEqual(status.code, .unknown)
        XCTAssertEqual(status.message, "AppleScript error: boom")
    }
}
