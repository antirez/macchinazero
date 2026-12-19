-- Never return tallies, other members' participation or a third party's
-- nomination. Only the candidate and the electorate see the invitation.
local p,user,now = ARGV[1],ARGV[2],tonumber(ARGV[3])
local sub = ARGV[4] or ''
local call = redis.call
if sub ~= '' and not call('ZSCORE',p..'subs',sub) then return {} end
local ballot,seq = electionKeys(p,sub)
local function get(field) return call('HGET',ballot,field) end
local team = electorate(p,sub)
local founder = includes(team,user)
local expires = tonumber(get('expires') or 0)
local candidate = expires > now and get('candidate') or ''
local removal = candidate ~= '' and get('removal') == '1'
if not founder and (candidate == '' or removal or user ~= candidate) then return {} end
local nominees = candidate ~= '' and not removal and {candidate} or {}
return {team,call('GET',seq) or '0',candidate,
        get('serial') or 0,expires,get('accepted') or 0,get('by') == user and 1 or 0,
        removal and 1 or 0,roleAvatars(p,team,nominees)}
