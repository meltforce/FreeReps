import Foundation

/// What the route sync reads from HealthKit and sends to the server, so that the
/// unit tests can run its decisions on plain data: HKWorkout and HKWorkoutRoute
/// cannot be created outside HealthKit.
@MainActor
protocol WorkoutRouteIO {
    associatedtype Workout
    associatedtype Route
    associatedtype Point

    /// Calls `handler` with the workouts that start in the range, in pages.
    func streamWorkouts(
        from start: Date?, until end: Date?,
        handler: ([Workout]) async throws -> Void
    ) async throws
    func routes(of workout: Workout) async throws -> [Route]
    func points(of route: Route) async throws -> [Point]
    /// Returns whether anything was sent.
    func send(_ points: [Point], of workout: Workout) async throws -> Bool
}

@MainActor
enum RouteSync {
    /// Sends the routes of the workouts in a time range and returns how many were sent.
    static func run<IO: WorkoutRouteIO>(_ io: IO, since: Date?, until: Date?) async throws -> Int {
        var total = 0
        try await io.streamWorkouts(from: since, until: until) { workouts in
            for workout in workouts {
                let routes: [IO.Route]
                do {
                    routes = try await io.routes(of: workout)
                } catch let timeout as QueryTimeout {
                    throw timeout
                } catch { continue }
                for route in routes {
                    try Task.checkCancellation()
                    let points: [IO.Point]
                    do {
                        points = try await io.points(of: route)
                    } catch let timeout as QueryTimeout {
                        throw timeout
                    } catch { continue }
                    guard !points.isEmpty else { continue }
                    if try await io.send(points, of: workout) { total += 1 }
                }
            }
        }
        return total
    }
}
