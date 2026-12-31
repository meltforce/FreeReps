import Foundation

@MainActor
enum AnchoredRanges {
    /// Widens each span to whole buckets (aligned to local midnight, as the statistics
    /// queries are) and merges spans less than an hour apart, so a burst of samples
    /// becomes one query instead of hundreds.
    nonisolated static func merged(_ spans: [DateInterval], bucket: TimeInterval?) -> [DateInterval] {
        let calendar = Calendar.current
        func floorToBucket(_ date: Date) -> Date {
            guard let bucket else { return date }
            let day = calendar.startOfDay(for: date)
            return day.addingTimeInterval(floor(date.timeIntervalSince(day) / bucket) * bucket)
        }
        let widened = spans.map { span -> DateInterval in
            let start = floorToBucket(span.start)
            // The range end is exclusive; one second past the last start keeps an
            // individual sample, and a full bucket past the floor keeps an aggregate.
            let end = bucket.map { floorToBucket(span.end).addingTimeInterval($0) } ?? span.end.addingTimeInterval(1)
            return DateInterval(start: start, end: max(end, start.addingTimeInterval(1)))
        }.sorted { $0.start < $1.start }

        var merged: [DateInterval] = []
        for range in widened {
            if let last = merged.last, range.start <= last.end.addingTimeInterval(3600) {
                merged[merged.count - 1] = DateInterval(start: last.start, end: max(last.end, range.end))
            } else {
                merged.append(range)
            }
        }
        return merged
    }

    /// Sends each range and then stores the anchor that covers them. A range that
    /// fails leaves the anchor where it was, so the next sync sends them again.
    ///
    /// An unreadable route may stay unreadable, so it does not hold back the ranges
    /// after it. Any other error ends the loop at once.
    static func send(
        _ ranges: [DateInterval],
        sync: (Date, Date) async throws -> Int,
        saveAnchor: () -> Void
    ) async throws -> Int {
        var count = 0
        var unreadable: UnreadableRoute?
        for range in ranges {
            try Task.checkCancellation()
            do {
                count += try await sync(range.start, range.end)
            } catch let error as UnreadableRoute {
                unreadable = error
            }
        }
        if let unreadable { throw unreadable }
        saveAnchor()
        return count
    }
}
