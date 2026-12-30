import Foundation

/// What the route sync reads from HealthKit and sends to the server, so that the
/// unit tests can run its decisions on plain data: HKWorkout and HKWorkoutRoute
/// cannot be created outside HealthKit.
@MainActor
protocol WorkoutRouteIO {
    associatedtype Workout
    associatedtype Route
    associatedtype Point

    /// Calls `handler` with the workouts that start in the range, in pages. With
    /// `includingOverlapping`, also with those that were still running at its start.
    func streamWorkouts(
        from start: Date?, until end: Date?, includingOverlapping: Bool,
        handler: ([Workout]) async throws -> Void
    ) async throws
    func routes(of workout: Workout) async throws -> [Route]
    func points(of route: Route) async throws -> [Point]
    /// Returns whether anything was sent.
    func send(_ points: [Point], of workout: Workout) async throws -> Bool
}

/// HealthKit failed to read a route. Thrown once the readable ones are sent.
struct UnreadableRoute: LocalizedError {
    let underlying: Error
    var errorDescription: String? { underlying.localizedDescription }
}

@MainActor
enum RouteSync {
    /// Sends the routes of the workouts in a time range and returns how many were sent.
    ///
    /// `anchored` is for a range that comes from the added routes themselves. A route
    /// starts at its first GPS fix, usually just after its workout, so the workout is
    /// looked up by overlap; by start date it would be missed. A route HealthKit fails
    /// to read then also fails the call, after the others are sent, because the stored
    /// anchor would otherwise move past it. The backfill skips such a route instead:
    /// it cannot complete while a window fails, and has no bound after which it gives up.
    static func run<IO: WorkoutRouteIO>(
        _ io: IO, since: Date?, until: Date?, anchored: Bool
    ) async throws -> Int {
        var total = 0
        var readError: Error?
        try await io.streamWorkouts(from: since, until: until, includingOverlapping: anchored) { workouts in
            for workout in workouts {
                let routes: [IO.Route]
                do {
                    routes = try await io.routes(of: workout)
                } catch let timeout as QueryTimeout {
                    throw timeout
                } catch is CancellationError {
                    throw CancellationError()
                } catch {
                    print("Routes of a workout not read: \(error.localizedDescription)")
                    readError = error
                    continue
                }
                for route in routes {
                    try Task.checkCancellation()
                    let points: [IO.Point]
                    do {
                        points = try await io.points(of: route)
                    } catch let timeout as QueryTimeout {
                        throw timeout
                    } catch is CancellationError {
                        throw CancellationError()
                    } catch {
                        print("Points of a route not read: \(error.localizedDescription)")
                        readError = error
                        continue
                    }
                    guard !points.isEmpty else { continue }
                    if try await io.send(points, of: workout) { total += 1 }
                }
            }
        }
        if anchored, let readError { throw UnreadableRoute(underlying: readError) }
        return total
    }
}
