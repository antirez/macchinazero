-- Check deadlines at the mutation itself. Cleanup is only housekeeping.
local function barred(p,name,sub,now)
    local function active(scope)
        return tonumber(redis.call('HGET',p..'u:'..name,'blocked:'..scope) or 0) > tonumber(now)
    end
    return active('') or (sub and sub ~= '' and active(sub))
end
local restriction = '!Participation is suspended. See Account → My moderation notices for details and appeals.'
