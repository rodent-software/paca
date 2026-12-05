import Darwin
import Foundation

/// An exclusive advisory lock on a file. Used to keep two Paca processes from
/// assembling the same image directory at once.
public final class FileLock {
  private var descriptor: Int32

  public init(path: String, blocking: Bool = false, shared: Bool = false) throws {
    descriptor = open(path, O_CREAT | O_RDWR, 0o644)
    guard descriptor >= 0 else {
      throw FileLockError.unavailable(path, errno)
    }
    let operation = (shared ? LOCK_SH : LOCK_EX) | (blocking ? 0 : LOCK_NB)
    if flock(descriptor, operation) != 0 {
      let code = errno
      Darwin.close(descriptor)
      descriptor = -1
      if code == EWOULDBLOCK || code == EAGAIN {
        throw FileLockError.busy(path)
      }
      throw FileLockError.unavailable(path, code)
    }
  }

  deinit { close() }

  public func close() {
    guard descriptor >= 0 else { return }
    flock(descriptor, LOCK_UN)
    Darwin.close(descriptor)
    descriptor = -1
  }
}

public enum FileLockError: Error, CustomStringConvertible {
  case busy(String)
  case unavailable(String, Int32)

  public var description: String {
    switch self {
    case .busy(let path):
      return "another process holds the lock \(path)"
    case .unavailable(let path, let code):
      return "could not lock \(path): \(String(cString: strerror(code)))"
    }
  }
}
