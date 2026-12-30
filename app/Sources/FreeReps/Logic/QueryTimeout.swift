import Foundation

/// HealthKit did not call a query's handler within the time limit.
struct QueryTimeout: LocalizedError {
    let label: String
    let limit: TimeInterval
    var errorDescription: String? {
        "HealthKit did not answer for \(label) within \(Int(limit / 60)) min. The next sync continues from here."
    }
}
