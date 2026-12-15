import XCTest
@testable import QunshaoEngine

/// 引擎退出提示（需求 §6 第 3 条）。
/// 铁律：必须给用户**可行动的**信息——发生了什么、后果、下一步；
/// 光写「退出码 N」不算。
final class EngineExitTests: XCTestCase {
    /// 每种退出码都必须有一个非空标题和非空说明。
    func testEveryCodeHasActionableInfo() throws {
        for code in [Int32(0), Int32(1), Int32(2), SIGTERM, SIGKILL, Int32(137), Int32(-9)] {
            let info = EngineExit.info(code: code)
            XCTAssertFalse(info.title.isEmpty, "退出码 \(code) 的标题不能为空")
            XCTAssertFalse(info.detail.isEmpty, "退出码 \(code) 的说明不能为空")
            XCTAssertFalse(info.actions.isEmpty, "退出码 \(code) 必须至少给一个动作")
            // 说明不能只是复述标题，那等于没说。
            XCTAssertNotEqual(info.detail, info.title, "退出码 \(code) 的说明不能等于标题")
            // 每条说明都应该超过一句话的长度，否则信息量不足。
            XCTAssertGreaterThan(info.detail.count, 8, "退出码 \(code) 的说明太短")
        }
    }

    /// 所有退出情形都必须能重启——这是用户唯一自救手段。
    func testAlwaysOffersRestart() throws {
        for code in [Int32(0), Int32(1), Int32(2), SIGTERM, SIGKILL] {
            XCTAssertTrue(EngineExit.info(code: code).actions.contains(.restart),
                          "退出码 \(code) 必须提供重启")
        }
        XCTAssertTrue(EngineExit.info(message: "找不到引擎").actions.contains(.restart))
    }

    /// 被强杀（SIGKILL）时引擎没机会收尾，必须提示看日志。
    func testSIGKILLWarnsAboutNoCleanup() throws {
        let info = EngineExit.info(code: SIGKILL)
        XCTAssertTrue(info.actions.contains(.openLog), "被强杀要看日志")
        XCTAssertTrue(info.detail.contains("强制"), "要说明是被强制结束")
    }

    /// 正常退出不该说「异常」——不制造恐慌。
    func testCleanExitIsNotAlarming() throws {
        let info = EngineExit.info(code: 0)
        XCTAssertFalse(info.detail.contains("异常"), "正常退出不能写成异常")
        XCTAssertFalse(info.actions.contains(.openLog), "正常退出不需要看日志")
        XCTAssertEqual(info.title, "引擎已退出")
    }

    /// 未知退出码要带上原码，方便用户汇报问题。
    func testUnknownCodeKeepsTheNumber() throws {
        let info = EngineExit.info(code: 42)
        XCTAssertTrue(info.title.contains("42"), "未知退出码要在标题里保留数字")
    }

    /// `failed` 变体：服务端/系统原文必须原样透出，壳不编造。
    func testFailedMessagePassesThrough() throws {
        let msg = "找不到 qunshao-engine（应随 .app 打包在 Contents/Resources）"
        let info = EngineExit.info(message: msg)
        XCTAssertEqual(info.title, "引擎未能启动")
        XCTAssertEqual(info.detail, msg, "原文必须原样透出")
    }

    /// 空 message 不能给出空说明。
    func testFailedMessageHandlesEmpty() throws {
        for m in ["", "   ", "\n"] {
            let info = EngineExit.info(message: m)
            XCTAssertFalse(info.detail.isEmpty, "空 message 也要有兜底说明")
        }
    }
}
