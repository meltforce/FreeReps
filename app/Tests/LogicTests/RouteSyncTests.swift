import XCTest
@testable import FreeRepsLogic

/// Workouts and routes as plain data. `streamWorkouts` selects by start date, the
/// way HealthKit does under `.strictStartDate`, or by overlap, as it does without.
@MainActor
final class FakeRouteIO: WorkoutRouteIO {
    struct Workout {
        let name: String
        let start: Date
        let end: Date
        var routes: [Route] = []
        var routesError: Error?
    }
    struct Route {
        var points: [Int] = [1]
        var error: Error?
    }

    var workouts: [Workout]
    private(set) var sent: [String] = []

    init(_ workouts: [Workout]) { self.workouts = workouts }

    func streamWorkouts(
        from start: Date?, until end: Date?, includingOverlapping: Bool,
        handler: ([Workout]) async throws -> Void
    ) async throws {
        let page = workouts.filter {
            (includingOverlapping ? $0.end : $0.start) >= start ?? .distantPast && $0.start < end ?? .distantFuture
        }
        if !page.isEmpty { try await handler(page) }
    }

    func routes(of workout: Workout) async throws -> [Route] {
        if let error = workout.routesError { throw error }
        return workout.routes
    }

    func points(of route: Route) async throws -> [Int] {
        if let error = route.error { throw error }
        return route.points
    }

    func send(_ points: [Int], of workout: Workout) async throws -> Bool {
        sent.append(workout.name)
        return true
    }
}

struct ReadFailure: Error {}

/// A time in seconds after a fixed point, so that the tests read as offsets.
func at(_ seconds: TimeInterval) -> Date { Date(timeIntervalSince1970: 1_800_000_000 + seconds) }

@MainActor
final class RouteSyncTests: XCTestCase {

    /// Catches a workout in the range whose routes are not sent, and one outside of
    /// it that is.
    func testSendsEveryRouteOfTheWorkoutsInRange() async throws {
        let io = FakeRouteIO([
            .init(name: "before", start: at(-10), end: at(-5), routes: [.init()]),
            .init(name: "run", start: at(0), end: at(100), routes: [.init(), .init()]),
            .init(name: "walk", start: at(200), end: at(300), routes: [.init()]),
        ])
        let count = try await RouteSync.run(io, since: at(0), until: at(400), anchored: false)
        XCTAssertEqual(io.sent, ["run", "run", "walk"])
        XCTAssertEqual(count, 3)
    }

    /// Catches a request without points, and a count that includes a route that was
    /// not sent.
    func testRouteWithoutPointsIsNotSent() async throws {
        let io = FakeRouteIO([
            .init(name: "run", start: at(0), end: at(100), routes: [.init(points: [])]),
        ])
        let count = try await RouteSync.run(io, since: at(0), until: at(400), anchored: false)
        XCTAssertEqual(io.sent, [])
        XCTAssertEqual(count, 0)
    }

    /// Catches a backfill that stops at the first route HealthKit cannot read: it
    /// would resume at the same window and never complete.
    func testBackfillSkipsUnreadableRoutes() async throws {
        let io = FakeRouteIO([
            .init(name: "no routes", start: at(0), end: at(10), routesError: ReadFailure()),
            .init(name: "no points", start: at(20), end: at(30), routes: [.init(error: ReadFailure())]),
            .init(name: "readable", start: at(40), end: at(50), routes: [.init()]),
        ])
        let count = try await RouteSync.run(io, since: at(0), until: at(400), anchored: false)
        XCTAssertEqual(io.sent, ["readable"])
        XCTAssertEqual(count, 1)
    }

    /// Catches a query time limit handled like an unreadable route: each following
    /// query would wait its full limit as well.
    func testQueryTimeoutEndsTheSync() async {
        let io = FakeRouteIO([
            .init(name: "run", start: at(0), end: at(10), routesError: QueryTimeout(label: "test", limit: 600)),
            .init(name: "walk", start: at(20), end: at(30), routes: [.init()]),
        ])
        do {
            _ = try await RouteSync.run(io, since: at(0), until: at(400), anchored: false)
            XCTFail("the timeout was swallowed")
        } catch {
            XCTAssertTrue(error is QueryTimeout, "\(error)")
        }
        XCTAssertEqual(io.sent, [])
    }

    /// Catches the bug of issue 45: the range starts at the route's first GPS fix, a
    /// second after the workout, and the workout is not found by its start date.
    func testAnchoredSyncSendsARouteThatStartsAfterItsWorkout() async throws {
        let io = FakeRouteIO([.init(name: "run", start: at(0), end: at(100), routes: [.init()])])
        let count = try await RouteSync.run(io, since: at(1), until: at(101), anchored: true)
        XCTAssertEqual(io.sent, ["run"])
        XCTAssertEqual(count, 1)
    }

    /// Catches the same bug where two workouts share one range: only the second one
    /// starts inside of it.
    func testAnchoredSyncSendsBothOfTwoWorkoutsInARow() async throws {
        let io = FakeRouteIO([
            .init(name: "run", start: at(0), end: at(100), routes: [.init()]),
            .init(name: "walk", start: at(110), end: at(200), routes: [.init()]),
        ])
        _ = try await RouteSync.run(io, since: at(1), until: at(201), anchored: true)
        XCTAssertEqual(io.sent, ["run", "walk"])
    }

    /// Catches a backfill window that also takes workouts from the window before it.
    func testBackfillSelectsWorkoutsByStartDate() async throws {
        let io = FakeRouteIO([.init(name: "run", start: at(0), end: at(100), routes: [.init()])])
        let count = try await RouteSync.run(io, since: at(1), until: at(400), anchored: false)
        XCTAssertEqual(io.sent, [])
        XCTAssertEqual(count, 0)
    }

    /// Catches an unreadable route that is skipped without an error, which lets the
    /// anchor move past it, and one that keeps the routes after it from being sent.
    func testAnchoredSyncReportsAnUnreadableRouteAfterSendingTheOthers() async {
        for broken in [
            FakeRouteIO.Workout(name: "run", start: at(0), end: at(10), routesError: ReadFailure()),
            FakeRouteIO.Workout(name: "run", start: at(0), end: at(10), routes: [.init(error: ReadFailure())]),
        ] {
            let io = FakeRouteIO([broken, .init(name: "walk", start: at(20), end: at(30), routes: [.init()])])
            do {
                _ = try await RouteSync.run(io, since: at(1), until: at(31), anchored: true)
                XCTFail("the read failure was swallowed")
            } catch {
                XCTAssertTrue(error is UnreadableRoute, "\(error)")
            }
            XCTAssertEqual(io.sent, ["walk"])
        }
    }

    /// Catches a cancelled query taken for an unreadable route: the sync would go on
    /// after the user stopped it.
    func testCancellationEndsTheSync() async {
        let io = FakeRouteIO([
            .init(name: "run", start: at(0), end: at(10), routesError: CancellationError()),
            .init(name: "walk", start: at(20), end: at(30), routes: [.init()]),
        ])
        do {
            _ = try await RouteSync.run(io, since: at(0), until: at(400), anchored: false)
            XCTFail("the cancellation was swallowed")
        } catch {
            XCTAssertTrue(error is CancellationError, "\(error)")
        }
        XCTAssertEqual(io.sent, [])
    }
}
