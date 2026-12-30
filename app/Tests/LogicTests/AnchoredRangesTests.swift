import XCTest
@testable import FreeRepsLogic

@MainActor
final class AnchoredRangesTests: XCTestCase {

    private let ranges = [
        DateInterval(start: at(0), end: at(10)),
        DateInterval(start: at(10_000), end: at(10_010)),
    ]

    /// Catches an anchor stored before the ranges it covers have been sent.
    func testAnchorIsSavedAfterEveryRange() async throws {
        var log: [String] = []
        let count = try await AnchoredRanges.send(ranges, sync: { start, _ in
            log.append(start == at(0) ? "first" : "second")
            return 2
        }, saveAnchor: { log.append("anchor") })
        XCTAssertEqual(log, ["first", "second", "anchor"])
        XCTAssertEqual(count, 4)
    }

    /// Catches an anchor that moves past samples the server did not get: they are
    /// never reported as added again.
    func testFailedRangeKeepsTheAnchor() async {
        var saved = false
        do {
            _ = try await AnchoredRanges.send(ranges, sync: { start, _ in
                if start == at(10_000) { throw URLError(.networkConnectionLost) }
                return 1
            }, saveAnchor: { saved = true })
            XCTFail("the error was swallowed")
        } catch {
            XCTAssertTrue(error is URLError, "\(error)")
        }
        XCTAssertFalse(saved)
    }

    /// Catches an unreadable route that holds back the routes in later ranges, and an
    /// anchor that moves past it. The next sync reads it and may store the anchor.
    func testUnreadableRouteKeepsTheAnchorButNotTheLaterRanges() async throws {
        let first = FakeRouteIO.Workout(name: "run", start: at(0), end: at(10), routes: [.init(error: ReadFailure())])
        let second = FakeRouteIO.Workout(name: "walk", start: at(9_999), end: at(10_010), routes: [.init()])
        let io = FakeRouteIO([first, second])
        var saved = false
        func sync() async throws -> Int {
            try await AnchoredRanges.send(ranges, sync: { start, end in
                try await RouteSync.run(io, since: start, until: end, anchored: true)
            }, saveAnchor: { saved = true })
        }

        do {
            _ = try await sync()
            XCTFail("the read failure was swallowed")
        } catch {
            XCTAssertTrue(error is UnreadableRoute, "\(error)")
        }
        XCTAssertEqual(io.sent, ["walk"])
        XCTAssertFalse(saved)

        io.workouts[0].routes = [.init()]
        let count = try await sync()
        XCTAssertEqual(count, 2)
        XCTAssertEqual(io.sent, ["walk", "run", "walk"])
        XCTAssertTrue(saved)
    }

    /// Catches an aggregate range that starts or ends inside a bucket: the server
    /// would replace a whole hour with the sum of a part of it.
    func testAggregatedRangeCoversWholeBuckets() {
        let day = Calendar.current.startOfDay(for: at(0))
        let span = DateInterval(start: day.addingTimeInterval(2 * 3600 + 600), end: day.addingTimeInterval(3 * 3600 + 60))
        XCTAssertEqual(AnchoredRanges.merged([span], bucket: 3600), [
            DateInterval(start: day.addingTimeInterval(2 * 3600), end: day.addingTimeInterval(4 * 3600)),
        ])
    }

    /// Catches a merge that drops a span, or one that joins spans hours apart and
    /// re-sends everything between them.
    func testOnlySpansWithinAnHourAreMerged() {
        let spans = [
            DateInterval(start: at(20_000), end: at(20_100)),
            DateInterval(start: at(0), end: at(100)),
            DateInterval(start: at(1_000), end: at(1_100)),
        ]
        XCTAssertEqual(AnchoredRanges.merged(spans, bucket: nil), [
            DateInterval(start: at(0), end: at(1_101)),
            DateInterval(start: at(20_000), end: at(20_101)),
        ])
    }
}
