// Ported unchanged from sqlswift (Sources/SQLDocCore/Banquet, e56a3cc),
// less serialize(filters:), which needs sqlswift's ColumnFilter.
import Foundation

/// Canonicalizer and serializer for Banquet URLs and app states.
public enum BanquetSerializer {

    /// Serializes a `Banquet` object into a canonical Banquet URL string.
    public static func canonicalString(for banquet: Banquet) -> String {
        var base = ""

        if let scheme = banquet.scheme, !scheme.isEmpty {
            base += "\(scheme)://"
            if let host = banquet.host, !host.isEmpty {
                base += host
                if let port = banquet.port, !port.isEmpty {
                    base += ":\(port)"
                }
            }
            if !banquet.dataSetPath.isEmpty {
                if !base.hasSuffix("/") && !banquet.dataSetPath.hasPrefix("/") {
                    base += "/"
                }
                base += banquet.dataSetPath
            }
        } else {
            base = banquet.dataSetPath
        }

        // Table
        if !banquet.table.isEmpty {
            if !base.isEmpty && !base.hasSuffix("/") {
                base += "/"
            }
            base += banquet.table
        }

        // Column / Sort / Slice modifiers in path
        var pathModifiers: [String] = []

        // Sort marker (+col / -col) sits inside the column list, so a sorted column
        // is always shown. Sorting by a column that is projected out can't be
        // written that way — it goes in `?sort=…&order=desc` instead.
        var sortParams: [String] = []
        let sortCol = banquet.sortColumn ?? ""
        let hasProjection = !banquet.select.isEmpty && banquet.select != ["*"]
        let marker = banquet.isSortDesc ? "-" : "+"
        if hasProjection {
            if !sortCol.isEmpty, banquet.select.contains(where: { $0.lowercased() == sortCol.lowercased() }) {
                var marked = false
                let cols = banquet.select.map { c -> String in
                    if !marked, c.lowercased() == sortCol.lowercased() { marked = true; return marker + c }
                    return c
                }
                pathModifiers.append(cols.joined(separator: ","))
            } else {
                pathModifiers.append(banquet.select.joined(separator: ","))
                if !sortCol.isEmpty {
                    sortParams.append("sort=\(sortCol)")
                    if banquet.isSortDesc { sortParams.append("order=desc") }
                }
            }
        } else if !sortCol.isEmpty {
            pathModifiers.append("\(marker)\(sortCol)")
        }

        if !pathModifiers.isEmpty {
            let combined = pathModifiers.joined(separator: ",")
            if !base.isEmpty && !base.hasSuffix("/") {
                base += "/"
            }
            base += combined
        }

        // Slice notation [offset:offset+limit]
        if let offset = banquet.offset, let limit = banquet.limit {
            base += "[\(offset):\(offset + limit)]"
        } else if let offset = banquet.offset {
            base += "[\(offset):]"
        } else if let limit = banquet.limit {
            base += "[0:\(limit)]"
        }

        // Query parameters (?where=...&groupby=...&custom)
        var queryParams: [String] = []
        if let whereClause = banquet.whereClause, !whereClause.isEmpty {
            queryParams.append("where=\(whereClause)")
        }

        queryParams.append(contentsOf: sortParams)

        if let groupBy = banquet.groupBy, !groupBy.isEmpty {
            queryParams.append("groupby=\(groupBy)")
        }

        if let having = banquet.having, !having.isEmpty {
            queryParams.append("having=\(having)")
        }

        for extra in banquet.extraQueryParams {
            let trimmed = extra.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty && !queryParams.contains(trimmed) {
                queryParams.append(trimmed)
            }
        }

        if !queryParams.isEmpty {
            base += "?" + queryParams.joined(separator: "&")
        }

        return base
    }
}
