import XCTest
@testable import FreeReps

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

    /// Catches an aggregate range that starts or ends inside a bucket: the server
    /// would replace a whole hour with the sum of a part of it.
    func testAggregatedRangeCoversWholeBuckets() {
        let day = Calendar.current.startOfDay(for: at(0))
        let span = DateInterval(start: day.addingTimeInterval(2 * 3600 + 600), end: day.addingTimeInterval(3 * 3600 + 60))
        XCTAssertEqual(SyncService.mergedRanges([span], bucket: 3600), [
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
        XCTAssertEqual(SyncService.mergedRanges(spans, bucket: nil), [
            DateInterval(start: at(0), end: at(1_101)),
            DateInterval(start: at(20_000), end: at(20_101)),
        ])
    }
}
