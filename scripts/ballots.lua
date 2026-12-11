-- At most sixteen nominations per community. Remove an expired ballot or
-- one involving a retired member, including their unspent approval.
local function cleanBallots(p,sub,now,retired)
    local key = p..'ballots:'..sub
    local rows = redis.call('HGETALL',key)
    local count = 0
    for i=1,#rows,2 do
        local by,voter,expiry = string.match(rows[i+1],'^([^:]+):([^:]*):(%d+)$')
        if tonumber(expiry) <= now or rows[i] == retired or by == retired or voter == retired then
            redis.call('HDEL',key,rows[i])
        else
            count = count+1
        end
    end
    return count
end
