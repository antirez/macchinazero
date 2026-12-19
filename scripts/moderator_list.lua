-- Read both rosters, the form version and any private decisions in one
-- snapshot. Administrators can see the same roster as ordinary members.
local p,sub,user,now = ARGV[1],ARGV[2],ARGV[3],tonumber(ARGV[4])
local call = redis.call
local signature,team = teamSignature(p,sub)
local admins = call('ZRANGE',p..'mods:'..sub,0,63)
local pending,nominees = {},{}
if includes(team,user) then
    local active = adminBallots(p,sub,now,signature)
    -- Flat rows in Go nomination field order. Return the count and the
    -- viewer's own state, never the roster of approval markers.
    for name,entry in pairs(active) do
        if not entry.removal then nominees[#nominees+1] = name end
        local marker = approvalMarker(ARGV[5],entry.round)
        pending[#pending+1] = name
        pending[#pending+1] = entry.expires
        pending[#pending+1] = entry.removal and 1 or 0
        pending[#pending+1] = entry.by == marker and 1 or 0
        pending[#pending+1] = entry.votes[marker] and 1 or 0
        pending[#pending+1] = approvals(entry)
    end
end
return {call('HGET',p..'mod-versions',sub) or 0,admins,team,pending,roleAvatars(p,admins,team,nominees)}
